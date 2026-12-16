/**
 * @Time: 2026/12/16 13:00
 * @Author: jzechen
 * @File: source_zip.go
 * @Software: GoLand toresa
 */

package material

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"sort"
	"strings"

	"github.com/jzechen/toresa/pkg/manager/dto"
	"github.com/jzechen/toresa/pkg/manager/mdb"
	"github.com/jzechen/toresa/pkg/manager/storage"
	"github.com/jzechen/toresa/pkg/manager/utils/errcode"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"k8s.io/klog/v2"
)

// maxZipEntrySize zip 包内单条目读取上限（Polyhaven 2k 贴图在个位数 MiB 量级；
// 包内声明大小可伪造，解压读取按上限探测超限，不静默截断）。
const maxZipEntrySize = 64 << 20 // 64 MiB

// GetSourceZipEntry 直出 3D 源素材 zip 包内条目（spec §3.1，#114）：仅对
// media_type=model 且 storage_key 为 .zip 的源素材开放，按包内相对路径返回
// gltf/贴图，供 model-viewer 加载（贴图相对路径经同端点解析）。路径规范化
// 拒绝 `..` 与绝对路径；根路径（/files/）解析包内主 gltf 文件。zip 缺失按
// 404 处理、损坏按 5xx 处理——前端对两类失败都回退来源缩略图，不视为错误页。
func (h *Handler) GetSourceZipEntry(ctx context.Context, req *dto.GetSourceZipEntryReq) (*dto.SourceZipEntryRsp, error) {
	var sm mdb.SourceMaterial
	err := h.source.FindOne(ctx, bson.D{{Key: "_id", Value: req.SourceID}}).Decode(&sm)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return nil, errcode.NotFound
	}
	if err != nil {
		return nil, fmt.Errorf("find source material failed with %w", err)
	}
	if sm.MediaType != mdb.MediaTypeModel || !strings.HasSuffix(sm.StorageKey, ".zip") {
		// 端点只对 3D zip 源素材开放；其他类型按资源不存在处理
		return nil, errcode.NotFound
	}

	name, ok := cleanZipEntryPath(req.Path)
	if !ok {
		return nil, errcode.InvalidArgument
	}
	if h.store == nil {
		return nil, errcode.ServerErr // 未配置对象存储属服务端故障（评审规则 2）
	}

	size, err := h.store.Stat(ctx, sm.StorageKey)
	if err != nil {
		if storage.IsNoSuchKey(err) {
			return nil, errcode.NotFound // zip 缺失属数据缺失，前端回退缩略图
		}
		return nil, fmt.Errorf("stat source bundle %s failed with %w", sm.StorageKey, err)
	}

	// archive/zip 依 io.ReaderAt 读中央目录与条目：按需分段拉取，不整包进内存
	zr, err := zip.NewReader(h.store.ReaderAt(ctx, sm.StorageKey, size), size)
	if err != nil {
		err = fmt.Errorf("open source bundle %s: %w", sm.StorageKey, err)
		klog.ErrorS(err, "source bundle corrupted", "sourceID", sm.Id_)
		return nil, errcode.ServerErr // zip 损坏属数据损坏（服务端故障），前端回退缩略图
	}

	entry, err := resolveZipEntry(zr, name)
	if err != nil {
		return nil, err
	}
	data, err := readZipEntry(entry)
	if err != nil {
		err = fmt.Errorf("read source bundle %s entry %s: %w", sm.StorageKey, entry.Name, err)
		klog.ErrorS(err, "read source bundle entry failed", "sourceID", sm.Id_)
		return nil, errcode.ServerErr
	}
	return &dto.SourceZipEntryRsp{Data: data, ContentType: zipEntryContentType(entry.Name)}, nil
}

// resolveZipEntry 按规范化后的相对路径精确匹配包内条目；根路径（空）解析
// 包内主 gltf（取排序后第一个 .gltf，Polyhaven 包内唯一，确定性行为）。
func resolveZipEntry(zr *zip.Reader, name string) (*zip.File, error) {
	if name == "" {
		var candidates []string
		byName := make(map[string]*zip.File)
		for _, f := range zr.File {
			if strings.HasSuffix(strings.ToLower(f.Name), ".gltf") {
				candidates = append(candidates, f.Name)
				byName[f.Name] = f
			}
		}
		if len(candidates) == 0 {
			return nil, errcode.NotFound // 无 gltf 的包按条目缺失处理
		}
		sort.Strings(candidates)
		return byName[candidates[0]], nil
	}
	for _, f := range zr.File {
		if f.Name == name {
			return f, nil
		}
	}
	return nil, errcode.NotFound
}

// readZipEntry 读取并解压一条包内条目：限界读取并探测超限（不静默截断，
// CODING_STANDARDS 规则 7；包内声明大小可伪造）。
func readZipEntry(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, fmt.Errorf("open zip entry %s: %w", f.Name, err)
	}
	defer rc.Close()

	data, err := io.ReadAll(io.LimitReader(rc, maxZipEntrySize+1))
	if err != nil {
		return nil, fmt.Errorf("read zip entry %s: %w", f.Name, err)
	}
	if len(data) > maxZipEntrySize {
		return nil, fmt.Errorf("zip entry %s exceeds %d bytes limit", f.Name, maxZipEntrySize)
	}
	return data, nil
}

// cleanZipEntryPath 规范化 zip 条目相对路径（gin 通配符传入，含前导 /）：
// 拒绝 `..`（任何层级，即便可归一化）、绝对路径、反斜杠分隔与 NUL 字节；
// 安全的相对路径返回去前导斜杠后的干净形态；根路径（"/" 或空）返回空串。
// 显式做一次 URL 解码兜底（gin UseRawPath 开启时通配符可能仍是编码形态），
// 解码失败按不可信路径拒绝。
func cleanZipEntryPath(raw string) (string, bool) {
	if decoded, err := url.PathUnescape(raw); err == nil {
		raw = decoded
	} else {
		return "", false
	}
	raw = strings.TrimPrefix(raw, "/")
	if raw == "" {
		return "", true // 根路径：由调用方解析主 gltf
	}
	if strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, "\\\x00") {
		// 去掉通配符前导斜杠后仍以 / 开头：绝对路径形态（//etc/passwd）
		return "", false
	}
	// `..` 段一律拒绝（规范化放行会掩盖非法形态，按规格显式拒绝）
	for _, seg := range strings.Split(raw, "/") {
		if seg == ".." {
			return "", false
		}
	}
	cleaned := path.Clean(raw)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	return cleaned, true
}

// zipEntryContentType 按包内条目扩展名给出 Content-Type：gltf 声明为
// model/gltf+json，贴图给 image/*（model-viewer 纹理加载），其余回退通用
// 二进制（.bin/.ktx2 等由 three.js 按内容处理，Content-Type 不参与解析）。
func zipEntryContentType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".gltf":
		return "model/gltf+json"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".webp":
		return "image/webp"
	case ".ktx2":
		return "image/ktx2"
	default:
		return "application/octet-stream"
	}
}

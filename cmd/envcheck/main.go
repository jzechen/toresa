// @Time: 2026/12/12
// @Author: jzechen
// @File: main.go
// @Software: toresa envcheck

// envcheck：本地开发环境自检（规则与修复提示见 docs/development.md）。
//
// 用法：go run ./cmd/envcheck
// 退出码：全部通过 0；任一失败 1。只做本地断言，不拉取镜像、不启动服务。
//
// 检查项：容器 CLI 与 compose provider 可用、MinIO 归档镜像本地存在
// （上游已下架、无法在线补拉，故列为硬性项）、MongoDB/MinIO 服务健康。
package main

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"time"
)

const minioRef = "docker.io/minio/minio:RELEASE.2024-01-16T16-07-38Z"

type check struct {
	name string
	hint string
	run  func(cli string) error
}

func main() {
	cli, cliErr := containerCLI()
	checks := []check{
		{
			name: "容器 CLI（podman/docker）与守护端可达",
			hint: "Windows: podman machine start；macOS: colima start",
			run:  func(string) error { return cliErr },
		},
		{
			name: "compose provider（<cli> compose version）",
			hint: "Windows: docker-compose 独立二进制放进 PATH（见 docs/development.md Windows+Podman 节）",
			run: func(cli string) error {
				return exec.Command(cli, "compose", "version").Run()
			},
		},
		{
			name: fmt.Sprintf("归档镜像本地存在（%s）", minioRef),
			hint: "上游已下架无法在线拉取；自建方法见 docs/development.md（GitHub release 二进制 + FROM scratch）",
			run: func(cli string) error {
				return exec.Command(cli, "image", "inspect", minioRef).Run()
			},
		},
		{
			name: "MongoDB 服务可达（127.0.0.1:27017）",
			hint: "deps: up 任务，或 podman compose up -d",
			run: func(string) error {
				c, err := net.DialTimeout("tcp", "127.0.0.1:27017", 2*time.Second)
				if err == nil {
					_ = c.Close()
				}
				return err
			},
		},
		{
			name: "MinIO 服务健康（127.0.0.1:9000 /minio/health/live）",
			hint: "deps: up 任务，或 podman compose up -d",
			run: func(string) error {
				cl := &http.Client{Timeout: 3 * time.Second}
				resp, err := cl.Get("http://127.0.0.1:9000/minio/health/live")
				if err != nil {
					return err
				}
				defer resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					return fmt.Errorf("HTTP %d", resp.StatusCode)
				}
				return nil
			},
		},
	}

	failed := 0
	for _, c := range checks {
		err := c.run(cli)
		status, detail := "PASS", ""
		if err != nil {
			status, detail = "FAIL", " — "+err.Error()+"；提示: "+c.hint
			failed++
		}
		fmt.Printf("[%s] %s%s\n", status, c.name, detail)
	}

	// 平台提示（非检查项）：testcontainers 的环境变量已在 .vscode windows 分支配置
	if runtime.GOOS == "windows" {
		fmt.Println("[INFO] Git Bash 手动跑集成测试需加 MSYS_NO_PATHCONV=1（MSYS 会改写 /var/run/docker.sock 形式的变量值）")
	}

	if failed > 0 {
		fmt.Printf("\n%d/%d 项未通过，修复提示见 docs/development.md\n", failed, len(checks))
		os.Exit(1)
	}
	fmt.Printf("\n全部 %d 项通过\n", len(checks))
}

// containerCLI 返回优先使用的容器 CLI 名（podman 优先，docker 兜底），
// 并探测守护端是否可达。CLI 为空串表示两者都不可用；非空时以 cliErr
// 携带守护端探测结果（nil 即可达）。
func containerCLI() (string, error) {
	for _, cli := range []string{"podman", "docker"} {
		if _, err := exec.LookPath(cli); err != nil {
			continue
		}
		if err := exec.Command(cli, "ps").Run(); err != nil {
			return cli, fmt.Errorf("%s 已安装但守护端不可达: %w", cli, err)
		}
		return cli, nil
	}
	return "", errors.New("PATH 中未找到 podman/docker")
}

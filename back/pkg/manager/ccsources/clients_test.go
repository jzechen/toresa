/**
 * @Time: 2026/12/15 12:00
 * @Author: jzechen
 * @File: clients_test.go
 * @Software: GoLand toresa
 */

package ccsources

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// testInterval 测试自限速（尽快跑完）
const testInterval = time.Millisecond

func TestNASAClientSearchAndAssets(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		require.Equal(t, "jupiter", q.Get("q"))
		require.Equal(t, "video", q.Get("media_type"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"collection": map[string]any{
				"items": []any{
					map[string]any{
						"data": []any{map[string]any{
							"nasa_id":       "NHQ_2020_0311_Going Forward",
							"title":         "Going Forward",
							"photographer":  "Bill Ingalls",
							"date_created":  "2020-03-11T00:00:00Z",
							"keywords":      []string{"Jupiter"},
						}},
						"links": []any{map[string]any{
							"href": "https://images-assets.nasa.gov/thumb.jpg",
							"rel":  "preview",
						}},
					},
				},
			},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewNASAClient(srv.URL, "toresa-test", testInterval)
	items, thumbs, err := c.SearchVideos(context.Background(), "jupiter", 1, 20)
	require.NoError(t, err)
	require.Len(t, items, 1)
	require.Equal(t, "NHQ_2020_0311_Going Forward", items[0].NASAID)
	require.Equal(t, "Bill Ingalls", items[0].Photographer)
	require.Equal(t, "https://images-assets.nasa.gov/thumb.jpg", thumbs[0])
}

func TestNASAPickVideoFile(t *testing.T) {
	files := []string{
		"https://images-assets.nasa.gov/video/x.srt",
		"https://images-assets.nasa.gov/video/x~orig.mov",
		"https://images-assets.nasa.gov/video/x~preview.mp4",
		"https://images-assets.nasa.gov/video/x~medium.mp4",
	}
	// medium 优先于 preview（码率适中质量够用）
	require.Equal(t, "https://images-assets.nasa.gov/video/x~medium.mp4", PickVideoFile(files))
	require.Equal(t, "", PickVideoFile([]string{"https://x/y.srt", "https://x/y~orig.mov"}))
}

func TestArchiveClientSearchMetadata(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/advancedsearch.php", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		require.Equal(t, "json", q.Get("output"))
		require.Equal(t, "(collection:nasa) AND mediatype:movies AND licenseurl:[* TO *]", q.Get("q"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"response": map[string]any{
				"numFound": 1,
				"docs": []any{map[string]any{
					"identifier": "some-film",
					"title":      "Some Film",
					"creator":    "Some Studio",
					"licenseurl": "https://creativecommons.org/licenses/by/4.0/",
				}},
			},
		})
	})
	mux.HandleFunc("/metadata/some-film", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"metadata": map[string]any{
				"identifier": "some-film",
				"title":      []string{"Some Film", "Alt Title"}, // 多值字段取首值
			},
			"files": []any{
				map[string]any{"name": "some-film.ogv", "format": "Ogg Video", "size": 100},
				map[string]any{"name": "some-film.mp4", "format": "h.264", "size": 200},
			},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewArchiveClient(srv.URL, "toresa-test", testInterval)
	items, numFound, err := c.SearchVideos(context.Background(), "collection:nasa", 1, 20)
	require.NoError(t, err)
	require.Equal(t, 1, numFound)
	require.Len(t, items, 1)
	require.Equal(t, "https://creativecommons.org/licenses/by/4.0/", items[0].LicenseURL)
	require.Equal(t, "Some Film", items[0].TitleText())

	md, err := c.Metadata(context.Background(), "some-film")
	require.NoError(t, err)
	require.Equal(t, "some-film.mp4", md.PickVideoFile())
	require.Equal(t, "Some Film", md.TitleText())
	require.Equal(t, srv.URL+"/download/some-film/some-film.mp4", c.DownloadURL("some-film", md.PickVideoFile()))
}

func TestCommonsClientSearchVideos(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/w/api.php", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		require.Equal(t, "query", q.Get("action"))
		require.Equal(t, "2", q.Get("formatversion"))
		require.Contains(t, q.Get("gsrsearch"), "filetype:video")
		require.Equal(t, "6", q.Get("gsrnamespace"))
		require.Equal(t, "20", q.Get("gsroffset")) // page=2 → offset
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"query": map[string]any{
				"pages": []any{map[string]any{
					"pageid": 123,
					"title":  "File:Moon.webm",
					"imageinfo": []any{map[string]any{
						"url":            "https://upload.wikimedia.org/Moon.webm?utm_source=x",
						"descriptionurl": "https://commons.wikimedia.org/wiki/File:Moon.webm",
						"user":           "OptimusPrimeBot",
						"mime":           "video/webm",
						"extmetadata": map[string]any{
							"LicenseShortName": map[string]any{"value": "CC BY-SA 4.0"},
							"Artist":           map[string]any{"value": "<a href='u'>Jane Doe</a>"},
							"LicenseUrl":       map[string]any{"value": "https://creativecommons.org/licenses/by-sa/4.0/"},
						},
					}},
				}},
			},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewCommonsClient(srv.URL, "toresa-test", testInterval)
	results, err := c.SearchVideos(context.Background(), "moon", 2, 20)
	require.NoError(t, err)
	require.Len(t, results, 1)
	ii := results[0].ImageInfo[0]
	require.Equal(t, "Jane Doe", ii.ArtistText())
	require.Equal(t, "CC BY-SA 4.0", ii.Meta("LicenseShortName"))
}

func TestPolyHavenClientIndexAndFiles(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/assets", func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "models", r.URL.Query().Get("type"))
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ArmChair_01": map[string]any{
				"authors":       map[string]any{"John": "All"},
				"categories":    []string{"Furniture"},
				"tags":          []string{"chair"},
				"thumbnail_url": "https://cdn.polyhaven.com/thumb.jpg",
			},
			"Bed_01": map[string]any{
				"authors": map[string]any{"Jane": "All"},
			},
		})
	})
	mux.HandleFunc("/files/ArmChair_01", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"gltf": map[string]any{
				"2k": map[string]any{
					"gltf": map[string]any{"url": "https://dl.polyhaven.org/ArmChair_01.gltf", "size": 10},
					"include": map[string]any{
						"ArmChair_01.bin":  map[string]any{"url": "https://dl.polyhaven.org/ArmChair_01.bin", "size": 20},
						"textures/diff.jpg": map[string]any{"url": "https://dl.polyhaven.org/diff.jpg", "size": 30},
					},
				},
			},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := NewPolyHavenClient(srv.URL, "toresa-test", testInterval)
	assets, err := c.ListModels(context.Background())
	require.NoError(t, err)
	require.Len(t, assets, 2)
	// 按 asset_id 排序：分页切片稳定
	require.Equal(t, "ArmChair_01", assets[0].AssetID)
	require.Equal(t, "Bed_01", assets[1].AssetID)

	files, err := c.Files(context.Background(), "ArmChair_01")
	require.NoError(t, err)
	resName, res := files.PickResolution()
	require.Equal(t, "2k", resName)
	require.Len(t, res.Include, 2)
	require.Equal(t, "ArmChair_01.gltf", path.Base(res.GLTF.URL))
}

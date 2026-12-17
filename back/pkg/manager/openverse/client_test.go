/**
 * @Time: 2026/12/11 11:00
 * @Author: jzechen
 * @File: client_test.go
 * @Software: GoLand toresa
 */

package openverse

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestSearchImagesParams(t *testing.T) {
	var gotPath string
	var gotQuery url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"result_count":1,"page_count":1,"page_size":5,"page":2,"results":[
			{"id":"abc","url":"https://cdn.example.com/a.jpg","license":"cc0","creator":"someone",
			 "foreign_landing_url":"https://example.com/a","attribution":"attr","width":10,"height":5}
		]}`))
	}))
	defer srv.Close()

	c := NewClient(&ClientConfig{BaseURL: srv.URL + "/v1", RequestInterval: time.Millisecond})
	rsp, err := c.SearchImages(context.Background(), "dog", "by,cc0", 2, 5)
	require.NoError(t, err)

	require.Equal(t, "/v1/images/", gotPath)
	require.Equal(t, "dog", gotQuery.Get("q"))
	require.Equal(t, "by,cc0", gotQuery.Get("license"))
	require.Equal(t, "2", gotQuery.Get("page"))
	require.Equal(t, "5", gotQuery.Get("page_size"))

	require.Equal(t, 1, rsp.ResultCount)
	require.Len(t, rsp.Results, 1)
	item := rsp.Results[0]
	require.Equal(t, "abc", item.ID)
	require.Equal(t, "https://cdn.example.com/a.jpg", item.URL)
	require.Equal(t, "cc0", item.License)
	require.Equal(t, "someone", item.Creator)
	require.Equal(t, "attr", item.Attribution)
}

func TestSearchImages429Backoff(t *testing.T) {
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if atomic.AddInt32(&calls, 1) == 1 {
			w.Header().Set("Retry-After", "0")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"detail":"rate limit exceeded"}`))
			return
		}
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer srv.Close()

	c := NewClient(&ClientConfig{BaseURL: srv.URL, RequestInterval: time.Millisecond})
	start := time.Now()
	rsp, err := c.SearchImages(context.Background(), "dog", "cc0", 1, 20)
	require.NoError(t, err)
	require.Empty(t, rsp.Results)
	require.Equal(t, int32(2), atomic.LoadInt32(&calls), "should retry after 429")
	require.GreaterOrEqual(t, time.Since(start), baseBackoff, "should back off before retrying")
}

func TestSearchImagesError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer srv.Close()

	c := NewClient(&ClientConfig{BaseURL: srv.URL, RequestInterval: time.Millisecond})
	_, err := c.SearchImages(context.Background(), "dog", "cc0", 1, 20)
	require.Error(t, err)
	require.Contains(t, err.Error(), "500")
}

func TestSearchImagesRateLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"results":[]}`))
	}))
	defer srv.Close()

	c := NewClient(&ClientConfig{BaseURL: srv.URL, RequestInterval: 50 * time.Millisecond})
	start := time.Now()
	for i := 0; i < 3; i++ {
		_, err := c.SearchImages(context.Background(), "dog", "cc0", 1, 20)
		require.NoError(t, err)
	}
	require.GreaterOrEqual(t, time.Since(start), 100*time.Millisecond,
		"consecutive requests should respect the configured interval")
}

func TestSearchAudioSampleRateTypes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/audio/", r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		// 同一端点实测会混发字符串/数字/null sample_rate
		_, _ = w.Write([]byte(`{"result_count":3,"page_count":1,"page_size":20,"page":1,"results":[
			{"id":"str","sample_rate":"44100","filetype":"mp3"},
			{"id":"num","sample_rate":48000,"filetype":"mp3"},
			{"id":"null","sample_rate":null,"filetype":"mp3"}
		]}`))
	}))
	defer srv.Close()

	c := NewClient(&ClientConfig{BaseURL: srv.URL + "/v1", RequestInterval: time.Millisecond})
	rsp, err := c.SearchAudio(context.Background(), "winter", "by,cc0", 1, 20)
	require.NoError(t, err)
	require.Len(t, rsp.Results, 3)
	require.Equal(t, FlexibleString("44100"), rsp.Results[0].SampleRate)
	require.Equal(t, FlexibleString("48000"), rsp.Results[1].SampleRate)
	require.Equal(t, FlexibleString(""), rsp.Results[2].SampleRate)
}

func TestClientTokenFlow(t *testing.T) {
	var tokenCalls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth_tokens/token/":
			atomic.AddInt32(&tokenCalls, 1)
			require.Equal(t, http.MethodPost, r.Method)
			require.Equal(t, "application/x-www-form-urlencoded", r.Header.Get("Content-Type"))
			require.NoError(t, r.ParseForm())
			_, _ = w.Write([]byte(`{"access_token":"tok-1","token_type":"Bearer","expires_in":36000}`))
		case "/images/":
			require.Equal(t, "Bearer tok-1", r.Header.Get("Authorization"))
			_, _ = w.Write([]byte(`{"results":[]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient(&ClientConfig{
		BaseURL:         srv.URL,
		ClientID:        "cid",
		ClientSecret:    "csecret",
		RequestInterval: time.Millisecond,
	})
	for i := 0; i < 3; i++ {
		_, err := c.SearchImages(context.Background(), "dog", "cc0", 1, 20)
		require.NoError(t, err)
	}
	require.Equal(t, int32(1), atomic.LoadInt32(&tokenCalls), "token should be fetched once and cached")
}

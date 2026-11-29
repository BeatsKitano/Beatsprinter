package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// 通过独立 HTTP 服务覆盖公开仓库的响应形态，不依赖外网、凭证或永久存在的最新标签。
func TestCheckRelease(t *testing.T) {
	const current = "v0.1.10"
	cases := []struct {
		name, body       string
		status           int
		newer, wantError bool
	}{
		{"同版", `{"tag_name":"v0.1.10"}`, 200, false, false},
		{"本地领先", `{"tag_name":"v0.1.9"}`, 200, false, false},
		{"新版", `{"tag_name":"v0.2.0"}`, 200, true, false},
		{"草稿", `{"tag_name":"v2.0.0","draft":true}`, 200, false, true},
		{"预发布", `{"tag_name":"v2.0.0","prerelease":true}`, 200, false, true},
		{"候选标签", `{"tag_name":"v2.0.0-rc.1"}`, 200, false, true},
		{"非法标签", `{"tag_name":"release"}`, 200, false, true},
		{"非 JSON", "bad gateway", 200, false, true},
		{"无正式版本", "", 404, false, true},
		{"超过限额", "", 429, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.Header.Get("Authorization") != "" {
					t.Error("应匿名读取公开版本")
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer server.Close()
			result, err := checkRelease(server.Client(), server.URL, current)
			if (err != nil) != tc.wantError || result.Available != tc.newer {
				t.Fatalf("检查结果 %+v，错误 %v", result, err)
			}
			if !tc.wantError && (result.Current != current || result.Latest == "") {
				t.Fatal("未返回两个版本号")
			}
		})
	}
}

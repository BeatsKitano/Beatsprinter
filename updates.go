package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"golang.org/x/mod/semver"
)

const releasesAPI = "https://api.github.com/repos/BeatsKitano/Beatsprinter/releases/latest"
const releasesPage = "https://github.com/BeatsKitano/Beatsprinter/releases/latest"

type UpdateInfo struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Available bool   `json:"available"`
}

// CheckForUpdate 只在桌面窗口调用，查询公开的 GitHub Release，无需令牌或打印服务就绪。
func (d *Desktop) CheckForUpdate() (UpdateInfo, error) {
	current, err := buildVersion()
	if err != nil {
		return UpdateInfo{}, err
	}
	return checkRelease(&http.Client{Timeout: 8 * time.Second}, releasesAPI, "v"+current)
}

func checkRelease(client *http.Client, endpoint, current string) (UpdateInfo, error) {
	req, err := http.NewRequest(http.MethodGet, endpoint, nil)
	if err != nil {
		return UpdateInfo{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Beatsprinter/"+current)
	res, err := client.Do(req)
	if err != nil {
		return UpdateInfo{}, errors.New("无法连接 GitHub，请检查网络后重试。")
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
	case http.StatusForbidden, http.StatusTooManyRequests:
		return UpdateInfo{}, errors.New("GitHub 暂时限制了访问，请稍后重试。")
	case http.StatusNotFound:
		return UpdateInfo{}, errors.New("GitHub 暂无可查询的正式版本。")
	default:
		return UpdateInfo{}, fmt.Errorf("GitHub 暂时无法提供版本信息（HTTP %d）。", res.StatusCode)
	}
	var release struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	// 正式版本与发布脚本使用同一格式；避免把预览版、无效标签或不完整响应当作升级。
	const maxResponseSize = 2 << 20
	if err := json.NewDecoder(io.LimitReader(res.Body, maxResponseSize)).Decode(&release); err != nil ||
		release.Draft || release.Prerelease || !semver.IsValid(release.Tag) ||
		semver.Prerelease(release.Tag) != "" || semver.Canonical(release.Tag) != release.Tag || !semver.IsValid(current) {
		return UpdateInfo{}, errors.New("GitHub 返回的正式版本信息无效，请稍后重试。")
	}
	return UpdateInfo{Current: current, Latest: release.Tag, Available: semver.Compare(release.Tag, current) > 0}, nil
}

// 地址固定指向项目 Releases。只在用户点击后打开系统浏览器，安装由用户决定。
func (d *Desktop) OpenLatestRelease() error {
	return application.Get().Browser.OpenURL(releasesPage)
}

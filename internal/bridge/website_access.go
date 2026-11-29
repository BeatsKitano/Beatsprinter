// 网站访问规则由本机控制台管理，独立于任务数据库，重建队列时仍保留原授权。
package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// 网站名不带协议和端口。仅精确匹配，避免授权父域时连带开放其他业务子域。
type WebsiteRules struct {
	Enabled bool     `json:"enabled"`
	Domains []string `json:"domains"`
}

func canonicalHost(host string) (string, error) {
	host = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if addr, err := netip.ParseAddr(host); err == nil && addr.Zone() == "" {
		return addr.String(), nil
	}
	if len(host) > 0 && len(host) <= 253 {
		valid := true
		for _, label := range strings.Split(host, ".") {
			if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' ||
				strings.Trim(label, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
				valid = false
				break
			}
		}
		if valid {
			return host, nil
		}
	}
	return "", fmt.Errorf("请输入完整域名或 IP，每行一个，例如 erp.example.com；请去掉协议、端口、路径和通配符")
}

func normalizeRules(r WebsiteRules) (WebsiteRules, error) {
	const maxDomains = 256
	names := make(map[string]bool)
	for _, s := range r.Domains {
		if strings.TrimSpace(s) == "" {
			continue
		}
		host, err := canonicalHost(s)
		if err != nil {
			return WebsiteRules{}, err
		}
		names[host] = true
		if len(names) > maxDomains {
			return WebsiteRules{}, fmt.Errorf("白名单最多可保存 %d 个域名", maxDomains)
		}
	}
	r.Domains = make([]string, 0, len(names))
	for name := range names {
		r.Domains = append(r.Domains, name)
	}
	slices.Sort(r.Domains)
	return r, nil
}

// 更新规则和最终入库互斥，使正在上传的文档也服从保存时的最新规则。
type websiteAccess struct {
	mu        sync.RWMutex
	rules     WebsiteRules
	path      string
	readError string
	sockets   map[*siteConnection]struct{}
}

type siteConnection struct {
	origin string
	cancel context.CancelFunc
}

// LoadWebsiteRules 在启动监听前调用。首次安装默认开放；已有配置损坏时拒绝网页访问，桌面仍可修复。
func (a *API) LoadWebsiteRules(path string) {
	p := &a.access
	p.path = path
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err == nil {
		var disk struct {
			Enabled *bool    `json:"enabled"`
			Domains []string `json:"domains"`
		}
		err = json.Unmarshal(data, &disk)
		if err == nil && disk.Enabled == nil {
			err = errors.New("配置缺少开关")
		}
		if err == nil {
			p.rules, err = normalizeRules(WebsiteRules{*disk.Enabled, disk.Domains})
		}
	}
	if err != nil {
		p.rules = WebsiteRules{Enabled: true}
		p.readError = "网站规则读取失败，网页访问已暂停。请重新填写并保存规则。"
	}
}

func (a *API) WebsiteRules() (WebsiteRules, string) {
	p := &a.access
	p.mu.RLock()
	defer p.mu.RUnlock()
	return WebsiteRules{p.rules.Enabled, slices.Clone(p.rules.Domains)}, p.readError
}

func (a *API) SaveWebsiteRules(input WebsiteRules) (WebsiteRules, error) {
	rules, err := normalizeRules(input)
	if err != nil {
		return WebsiteRules{}, err
	}
	p := &a.access
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := writeWebsiteRules(p.path, rules); err != nil {
		return WebsiteRules{}, fmt.Errorf("无法保存网站规则：%w", err)
	}
	p.rules, p.readError = rules, ""
	for conn := range p.sockets {
		if !p.permits(conn.origin) {
			conn.cancel()
		}
	}
	return rules, nil
}

// 先完整写入同目录临时文件，成功后才替换原配置并改变运行中的准入策略。
func writeWebsiteRules(path string, rules WebsiteRules) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".website-rules-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(rules)
	if err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

// 调用者持锁；HTTP 入口已校验标准浏览器 Origin。端口不参与域名匹配。
func (p *websiteAccess) permits(origin string) bool {
	if !p.rules.Enabled {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host, err := canonicalHost(u.Hostname())
	if err != nil {
		return false
	}
	_, found := slices.BinarySearch(p.rules.Domains, host)
	return found
}
func (p *websiteAccess) allowed(origin string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.permits(origin)
}

// 握手期间也可能修改策略。在同一临界区复核并登记，删除域名会同时取消指令和状态连接。
func (p *websiteAccess) register(conn *siteConnection) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.permits(conn.origin) {
		return false
	}
	if p.sockets == nil {
		p.sockets = make(map[*siteConnection]struct{})
	}
	p.sockets[conn] = struct{}{}
	return true
}
func (p *websiteAccess) remove(conn *siteConnection) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.sockets, conn)
}
func siteDenied() error {
	return issue("site-not-allowed", "此网站未加入打印助手的白名单", 403)
}

package pack

import (
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"
)

const maxDouyinURLRunes = 2048

// isDouyinHost 仅接受抖音主域名及其子域（含 iesdouyin.com 分享落地域）。
func isDouyinHost(host string) bool {
	host = strings.ToLower(host)
	for _, base := range []string{"douyin.com", "iesdouyin.com"} {
		if host == base || strings.HasSuffix(host, "."+base) {
			return true
		}
	}
	return false
}

// normalizeDouyinURL 校验并规范化角色包抖音主页链接：留空表示桌宠端不展示入口，非空仅接受抖音域名的 https 外链。
func normalizeDouyinURL(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if utf8.RuneCountInString(trimmed) > maxDouyinURLRunes {
		return "", fmt.Errorf("%w: 抖音主页链接不能超过 %d 字符", ErrInvalidMedia, maxDouyinURLRunes)
	}
	if strings.ContainsAny(trimmed, " \t\r\n") {
		return "", fmt.Errorf("%w: 抖音主页链接不能包含空白字符", ErrInvalidMedia)
	}
	u, err := url.Parse(trimmed)
	if err != nil || u.User != nil || u.Host == "" {
		return "", fmt.Errorf("%w: 抖音主页链接必须是完整的 https:// 网址", ErrInvalidMedia)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return "", fmt.Errorf("%w: 抖音主页链接必须以 https:// 开头", ErrInvalidMedia)
	}
	if !isDouyinHost(u.Hostname()) {
		return "", fmt.Errorf("%w: 抖音主页链接需指向抖音域名（douyin.com / iesdouyin.com）", ErrInvalidMedia)
	}
	return trimmed, nil
}

// displayDouyinURL 对读取路径上的历史或手改值做归一，非法值降级为空串，避免桌宠渲染点击无效的入口。
func displayDouyinURL(raw string) string {
	normalized, err := normalizeDouyinURL(raw)
	if err != nil {
		return ""
	}
	return normalized
}

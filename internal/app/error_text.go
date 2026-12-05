package app

import (
	"strings"
)

// errorText turns the errors users actually hit into "what happened + what to do".
//
// setError used to show err.Error() verbatim, so a failed subscription sync put
// `config: download: Get "https://...": dial tcp 1.2.3.4:443: i/o timeout` on
// screen: an internal prefix, the full URL (including its token) and a Go network
// error, with no next step. The raw text still goes to the log; the UI now shows
// the classification.
func errorText(err error, mixedPort int) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	lower := strings.ToLower(msg)

	switch {
	case strings.Contains(lower, "i/o timeout"), strings.Contains(lower, "deadline exceeded"),
		strings.Contains(lower, "connection timed out"), strings.Contains(lower, "timeout"):
		return "连接超时：该地址可能需要先有代理才能访问。请先导入一个可用节点并启动内核，再重试同步；如果订阅本身失效，请向服务商确认。"
	case strings.Contains(lower, "no such host"), strings.Contains(lower, "server misbehaving"):
		return "域名解析失败：检查网络与 DNS，或确认订阅地址没有写错。"
	case strings.Contains(lower, "certificate"), strings.Contains(lower, "x509"):
		return "TLS 证书校验失败：订阅服务器证书无效，或网络中间人拦截。不要在该地址上继续使用凭据。"
	case strings.Contains(lower, "401"), strings.Contains(lower, "403"), strings.Contains(lower, "unauthorized"), strings.Contains(lower, "forbidden"):
		return "订阅被拒绝（401/403）：链接可能已失效或更换域名，请从服务商处获取新的订阅链接。"
	case strings.Contains(lower, "too many redirects"), strings.Contains(lower, "redirect"):
		return "订阅地址重定向异常（跳转到明文 HTTP 或内网地址）：出于安全考虑已停止，请检查链接。"
	case strings.Contains(lower, "larger than"), strings.Contains(lower, "size"):
		return "订阅内容过大：可能不是配置（例如登录页或错误页），请确认链接返回的是 mihomo YAML。"
	case strings.Contains(lower, "yaml"), strings.Contains(lower, "unmarshal"), strings.Contains(lower, "parse"):
		return "配置解析失败：返回的内容不是有效的 mihomo 配置，请检查订阅是否过期，或先用编辑器打开原始配置确认。"
	case strings.Contains(lower, "address already in use"), strings.Contains(lower, "only one usage"):
		return "端口被占用：多半是另一个 Clash/mihomo 实例。关闭它，或在设置里换一个混合端口。"
	case strings.Contains(lower, "administrator"), strings.Contains(lower, "access is denied"):
		return "权限不足：TUN 需要管理员权限。请关闭 myclash 后右键「以管理员身份运行」。"
	case strings.Contains(lower, "script"):
		return "覆写脚本出错：脚本内容或返回的对象不合法。修正或删除脚本后重试（细节见日志）。"
	}
	return msg
}

// joinNames renders a list for a user-facing sentence.
func joinNames(names []string) string {
	out := ""
	for i, n := range names {
		if i > 0 {
			out += "、"
		}
		out += n
	}
	return out
}

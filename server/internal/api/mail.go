package api

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	mail "github.com/wneessen/go-mail"
)

// sendMail 通过 SMTP 发一封纯文本邮件，SMTP 会话、TLS、RFC 2047 主题与 MIME 编码统一交给 go-mail。
// 端口 465 走隐式 TLS，其它端口优先 STARTTLS（服务器不支持时保持兼容回退）。
func (a *API) sendMail(to, subject, body string) error {
	sc := a.smtpCfg()
	host := strings.TrimSpace(sc.Host)
	port := strings.TrimSpace(sc.Port)
	if port == "" {
		port = "465"
	}
	from := strings.TrimSpace(sc.From)
	if from == "" {
		from = strings.TrimSpace(sc.User)
	}
	if host == "" {
		return fmt.Errorf("SMTP 服务器未配置")
	}
	if from == "" {
		return fmt.Errorf("SMTP 发件人未配置")
	}
	portNum, err := strconv.Atoi(port)
	if err != nil || portNum < 1 || portNum > 65535 {
		return fmt.Errorf("SMTP 端口不合法：%q", port)
	}
	opts := []mail.Option{
		mail.WithPort(portNum),
		mail.WithTimeout(15 * time.Second),
		mail.WithTLSPolicy(mail.TLSOpportunistic),
	}
	if portNum == 465 {
		opts = append(opts, mail.WithSSL())
	}
	if sc.User != "" {
		opts = append(opts,
			mail.WithUsername(sc.User),
			mail.WithPassword(sc.Pass),
			mail.WithSMTPAuth(mail.SMTPAuthPlain),
		)
	}
	c, err := mail.NewClient(host, opts...)
	if err != nil {
		return err
	}
	m := mail.NewMsg()
	if err := m.FromFormat("Badseed", from); err != nil {
		return fmt.Errorf("SMTP 发件人地址不合法：%w", err)
	}
	if err := m.To(to); err != nil {
		return fmt.Errorf("收件人地址不合法：%w", err)
	}
	m.Subject(subject)
	m.SetBodyString(mail.TypeTextPlain, body)
	return c.DialAndSend(m)
}

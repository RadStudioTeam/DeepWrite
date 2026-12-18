package auth

import (
	"fmt"
	"html"
	"time"
)

// otpEmail is the rendered transactional email for a sign-in code.
type otpEmail struct {
	Subject string
	Text    string
	HTML    string
}

// buildOTPEmail renders the branded Chinese OTP email (text + HTML
// alternative) for DeepWrite. The code and validity window are the only
// dynamic values; the code is generated server-side as six digits.
func buildOTPEmail(code string, ttl time.Duration) otpEmail {
	minutes := int(ttl / time.Minute)
	if minutes < 1 {
		minutes = 1
	}
	validFor := fmt.Sprintf("%d 分钟", minutes)
	codeHTML := html.EscapeString(code)
	validHTML := html.EscapeString(validFor)

	text := fmt.Sprintf(`你好，

你正在登录 DeepWrite，本次验证码为：

    %s

验证码 %s内有效，仅可使用一次。请勿转发或告知他人。
为了账号安全，DeepWrite 工作人员不会向你索要验证码。

如果这不是你本人的操作，请忽略此邮件，你的账号不会受到影响。

— DeepWrite 团队
学术写作 · 研究助手
`, code, validFor)

	htmlBody := fmt.Sprintf(`<!DOCTYPE html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light">
<title>DeepWrite 验证码</title>
</head>
<body style="margin:0;padding:0;background-color:#f4f0e7;font-family:-apple-system,BlinkMacSystemFont,'Segoe UI','PingFang SC','Hiragino Sans GB','Microsoft YaHei',sans-serif;color:#1f2a24;">
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="background-color:#f4f0e7;padding:32px 16px;">
<tr><td align="center">
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0" style="max-width:540px;background-color:#fffdf8;border:1px solid #e6dfd1;border-radius:16px;overflow:hidden;">
<tr><td style="background-color:#14342b;padding:26px 32px;">
<div style="font-size:22px;line-height:1.3;font-weight:700;letter-spacing:0.5px;color:#f7f3e8;">DeepWrite</div>
<div style="font-size:12px;line-height:1.6;color:#a9c4b7;margin-top:4px;">学术写作 · 研究助手</div>
</td></tr>
<tr><td style="padding:34px 32px 28px;">
<p style="margin:0 0 10px;font-size:16px;line-height:1.8;color:#1f2a24;">你好，</p>
<p style="margin:0 0 26px;font-size:15px;line-height:1.9;color:#3d4a43;">你正在登录 DeepWrite。请输入下方验证码完成验证：</p>
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" border="0"><tr><td align="center" style="padding:0 0 26px;">
<div style="display:inline-block;background-color:#f7f1e4;border:1px solid #e8dcc3;border-radius:12px;padding:16px 24px;">
<span style="font-family:'SFMono-Regular',Consolas,'Liberation Mono',Menlo,monospace;font-size:34px;line-height:1.2;font-weight:700;letter-spacing:12px;color:#b3412f;">%s</span>
</div>
</td></tr></table>
<p style="margin:0 0 10px;font-size:14px;line-height:1.9;color:#3d4a43;">验证码 <strong style="color:#1f2a24;">%s内有效</strong>，仅可使用一次。</p>
<p style="margin:0 0 26px;font-size:14px;line-height:1.9;color:#b3412f;"><strong>请勿转发或告知他人。</strong>DeepWrite 工作人员不会向你索要验证码。</p>
<div style="border-top:1px solid #ece4d5;padding-top:18px;font-size:12px;line-height:1.9;color:#8a938c;">如果这不是你本人的操作，请忽略此邮件，你的账号不会受到影响。</div>
</td></tr>
<tr><td style="background-color:#faf6ec;padding:16px 32px;font-size:11px;line-height:1.8;color:#8a938c;">此邮件由系统自动发送，请勿直接回复。<br>DeepWrite · 让学术写作更从容</td></tr>
</table>
</td></tr>
</table>
</body>
</html>`, codeHTML, validHTML)

	return otpEmail{
		Subject: "DeepWrite 登录验证码",
		Text:    text,
		HTML:    htmlBody,
	}
}

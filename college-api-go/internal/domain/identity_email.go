package domain

import (
	"fmt"
	"html"
	"strings"
)

// Email is a rendered transactional email.
type Email struct {
	Subject string
	HTML    string
}

// Paths of the frontend pages the password emails link to.
const (
	SetPasswordPath   = "/criar-senha?token="     //nolint:gosec // G101: URL path, not a credential
	ResetPasswordPath = "/redefinir-senha?token=" //nolint:gosec // G101: URL path, not a credential
)

// SetPasswordEmail is sent when an administrator creates a user. The text is
// the Java ResendEmailAdapter's, verbatim.
func SetPasswordEmail(username, url string) Email {
	return Email{
		Subject: "Defina sua senha - Portal Universitário",
		HTML: textToHTML(fmt.Sprintf(`Olá, %s!

Sua conta foi criada no Portal Universitário.
Por favor, acesse o link abaixo para criar sua senha:

%s

Este link é válido por 24 horas. Após esse prazo será necessário solicitar um novo link ao administrador.

Atenciosamente,
Portal Universitário
`, username, url), url),
	}
}

// PasswordResetEmail answers a forgot-password request. The text is the Java
// ResendEmailAdapter's, verbatim.
func PasswordResetEmail(username, url string) Email {
	return Email{
		Subject: "Redefinição de senha - Portal Universitário",
		HTML: textToHTML(fmt.Sprintf(`Olá, %s!

Recebemos uma solicitação para redefinir a senha da sua conta no Portal Universitário.
Acesse o link abaixo para escolher uma nova senha:

%s

Este link é válido por 24 horas. Caso não tenha solicitado a redefinição, ignore este e-mail.

Atenciosamente,
Portal Universitário
`, username, url), url),
	}
}

// textToHTML renders the legacy plain-text body (Java sent it as `text`) as
// HTML with the same lines: every line is escaped, line breaks become <br>,
// and the line that is exactly link becomes an anchor.
func textToHTML(text, link string) string {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	for i, line := range lines {
		escaped := html.EscapeString(line)
		if line == link {
			escaped = `<a href="` + escaped + `">` + escaped + `</a>`
		}
		lines[i] = escaped
	}
	return "<div>" + strings.Join(lines, "<br>\n") + "</div>"
}

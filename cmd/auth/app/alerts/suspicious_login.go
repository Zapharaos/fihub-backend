// Package alerts builds the security alert emails sent to the users.
package alerts

import (
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/auth/app/otp/templates"
	"github.com/Zapharaos/fihub-backend/internal/i18n"
	"github.com/Zapharaos/go-at"
	"golang.org/x/text/language"
)

// SuspiciousLoginData describes the sign-in of a new country
type SuspiciousLoginData struct {
	Country string // country name or code
	Device  string // user agent summary
}

type suspiciousLoginTemplateData struct {
	Greeting    string
	MainContent string
}

const suspiciousLoginHTML = `
<h1>
	{{.Greeting}}
</h1>
<p>
	{{.MainContent}}
</p>
`

// BuildSuspiciousLoginEmail prepares the email sent when a login comes from a new country.
// Texts are translated with lingo (messages.<lang>.yaml) and rendered with the go-at templates.
func BuildSuspiciousLoginEmail(lang language.Tag, data SuspiciousLoginData) (subject, plainTextContent, htmlContent string, err error) {
	lang = i18n.Normalize(lang)
	subject = i18n.T(lang, "EmailSuspiciousLoginTitle", "New sign-in to your Fihub account from a new country", nil)
	plainTextContent = i18n.T(lang, "EmailSuspiciousLoginPlainText",
		"A sign-in to your Fihub account was detected from a new country ({{.Country}}) on {{.Device}}.", data)

	content := goat.Template{
		Name:       "suspicious_login",
		ContentRaw: suspiciousLoginHTML,
		Data: suspiciousLoginTemplateData{
			Greeting: i18n.T(lang, "EmailGreeting", "Hello!", nil),
			MainContent: i18n.T(lang, "EmailSuspiciousLoginContent",
				"A sign-in to your Fihub account was detected from a new country ({{.Country}}) on {{.Device}}.", data),
		},
	}
	labels := templates.LayoutLabels{
		Help:       i18n.T(lang, "EmailFooterHelp", "Need help? Contact us at", nil),
		Copyrights: i18n.T(lang, "EmailFooterCopyrights", "Copyright © {{.Year}}. All rights reserved.", map[string]int{"Year": time.Now().Year()}),
	}

	htmlContent, err = templates.Build(content, labels)
	if err != nil {
		// The plain text content is used instead of the HTML one
		htmlContent = plainTextContent
	}
	return subject, plainTextContent, htmlContent, err
}

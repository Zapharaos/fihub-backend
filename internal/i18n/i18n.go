// Package i18n translates the messages produced by the backend (API errors, exports, imports, emails) with lingo.
// The catalogue lives in config/translations as messages.<lang>.yaml (flat message ids). Translations are best
// effort: a missing catalogue or message falls back to the given default text.
package i18n

import (
	"bytes"
	"net/http"
	"strings"
	"text/template"

	"github.com/Zapharaos/lingo"
	"github.com/spf13/viper"
	"go.uber.org/zap"
	"golang.org/x/text/language"
)

const (
	// DefaultPath is the directory of the translation files
	DefaultPath = "config/translations"
	// Prefix groups the message catalogue: files are named messages.<lang>.yaml
	Prefix = "messages"
)

// Supported lists the languages of the catalogue
var Supported = []language.Tag{language.English, language.French}

var matcher = language.NewMatcher(Supported)

// DefaultLanguage returns the language configured by DEFAULT_LANGUAGE (English when missing or invalid)
func DefaultLanguage() language.Tag {
	if value := viper.GetString("DEFAULT_LANGUAGE"); value != "" {
		if tag, err := language.Parse(value); err == nil {
			return Normalize(tag)
		}
	}
	return language.English
}

// Init loads the catalogue and installs it as the global lingo service.
// A failure is returned but non fatal: translations then fall back to their default text.
func Init() error {
	service, err := lingo.NewI18n(DefaultLanguage(), DefaultPath, Prefix)
	if err != nil {
		return err
	}
	lingo.SetLocalizerService(service)
	zap.L().Info("Translations loaded", zap.String("path", DefaultPath), zap.String("default_language", DefaultLanguage().String()))
	return nil
}

// Normalize maps a language to the closest supported one (e.g. fr-CA to fr)
func Normalize(tag language.Tag) language.Tag {
	_, index, _ := matcher.Match(tag)
	return Supported[index]
}

// Negotiate returns the language of a request: the "lang" query parameter, else the Accept-Language header,
// else the default language.
func Negotiate(r *http.Request) language.Tag {
	if value := r.URL.Query().Get("lang"); value != "" {
		if tag, err := language.Parse(value); err == nil {
			return Normalize(tag)
		}
	}
	if header := r.Header.Get("Accept-Language"); header != "" {
		if tags, _, err := language.ParseAcceptLanguage(header); err == nil && len(tags) > 0 {
			return Normalize(tags[0])
		}
	}
	return DefaultLanguage()
}

// T translates a message. The fallback is returned when no catalogue is loaded or the message is unknown.
func T(tag language.Tag, id, fallback string, data interface{}) string {
	if lingo.GetLocalizerService() == nil {
		return render(fallback, data)
	}
	localizer, _, err := lingo.GetLocalizer(tag)
	if err != nil {
		return render(fallback, data)
	}
	translated, ok, err := lingo.Translate(localizer, &lingo.Message{ID: id, Data: data})
	if err != nil || !ok || translated == "" {
		return render(fallback, data)
	}
	return translated
}

// render executes the placeholders of a fallback text (the text itself when it has none or fails to render)
func render(text string, data interface{}) string {
	if data == nil || !strings.Contains(text, "{{") {
		return text
	}
	template, err := template.New("fallback").Parse(text)
	if err != nil {
		return text
	}
	var out bytes.Buffer
	if err := template.Execute(&out, data); err != nil {
		return text
	}
	return out.String()
}

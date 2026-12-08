package i18n

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zapharaos/lingo"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"
)

func TestNormalize(t *testing.T) {
	assert.Equal(t, language.French, Normalize(language.MustParse("fr-CA")))
	assert.Equal(t, language.English, Normalize(language.MustParse("en-GB")))
	assert.Equal(t, language.English, Normalize(language.MustParse("ja")))
}

func TestNegotiate(t *testing.T) {
	viper.Set("DEFAULT_LANGUAGE", "en")
	defer viper.Set("DEFAULT_LANGUAGE", "")

	r := httptest.NewRequest("GET", "/?lang=fr", nil)
	assert.Equal(t, language.French, Negotiate(r))

	r = httptest.NewRequest("GET", "/", nil)
	r.Header.Set("Accept-Language", "fr-FR,fr;q=0.9,en;q=0.8")
	assert.Equal(t, language.French, Negotiate(r))

	r = httptest.NewRequest("GET", "/?lang=zzz-invalid-tag-x", nil)
	assert.Equal(t, language.English, Negotiate(r))

	assert.Equal(t, language.English, Negotiate(httptest.NewRequest("GET", "/", nil)))

	viper.Set("DEFAULT_LANGUAGE", "fr")
	assert.Equal(t, language.French, Negotiate(httptest.NewRequest("GET", "/", nil)))
}

func TestT(t *testing.T) {
	// No catalogue: the fallback is returned
	restore := lingo.SetLocalizerService(nil)
	defer restore()
	assert.Equal(t, "fallback", T(language.English, "hello", "fallback", nil))
	assert.Equal(t, "Hi Ada", T(language.English, "hello", "Hi {{.Name}}", map[string]string{"Name": "Ada"}))
	assert.Equal(t, "Hi {{.Name", T(language.English, "hello", "Hi {{.Name", map[string]string{"Name": "Ada"}))

	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "messages.en.yaml"), []byte("hello: \"Hello {{.Name}}\"\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "messages.fr.yaml"), []byte("hello: \"Bonjour {{.Name}}\"\n"), 0o600))
	service, err := lingo.NewI18n(language.English, dir, Prefix)
	require.NoError(t, err)
	lingo.SetLocalizerService(service)

	data := map[string]string{"Name": "Ada"}
	assert.Equal(t, "Hello Ada", T(language.English, "hello", "fallback", data))
	assert.Equal(t, "Bonjour Ada", T(language.French, "hello", "fallback", data))
	assert.Equal(t, "fallback", T(language.French, "missing", "fallback", nil))
}

func TestInit_MissingCatalogue(t *testing.T) {
	// Tests run in the package directory: there is no config/translations here
	assert.Error(t, Init())
}

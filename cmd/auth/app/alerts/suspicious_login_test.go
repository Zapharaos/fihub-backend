package alerts

import (
	"path/filepath"
	"testing"

	"github.com/Zapharaos/lingo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"
)

func TestBuildSuspiciousLoginEmail(t *testing.T) {
	// The real catalogue of the project
	service, err := lingo.NewI18n(language.English, filepath.Join("..", "..", "..", "..", "config", "translations"), "messages")
	require.NoError(t, err)
	defer lingo.SetLocalizerService(service)()

	data := SuspiciousLoginData{Country: "Germany", Device: "Firefox"}

	subject, plain, html, err := BuildSuspiciousLoginEmail(language.English, data)
	assert.NoError(t, err)
	assert.Equal(t, "New sign-in to your Fihub account from a new country", subject)
	assert.Contains(t, plain, "Germany")
	assert.Contains(t, html, "Firefox")
	assert.Contains(t, html, "Hello!")

	subject, plain, html, err = BuildSuspiciousLoginEmail(language.French, data)
	assert.NoError(t, err)
	assert.Contains(t, subject, "nouveau pays")
	assert.Contains(t, plain, "Germany")
	assert.Contains(t, html, "Bonjour!")
}

func TestBuildSuspiciousLoginEmail_NoCatalogue(t *testing.T) {
	defer lingo.SetLocalizerService(nil)()

	subject, plain, _, err := BuildSuspiciousLoginEmail(language.French, SuspiciousLoginData{})
	assert.NoError(t, err)
	assert.NotEmpty(t, subject)
	assert.NotEmpty(t, plain)
}

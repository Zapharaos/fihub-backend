package authcookie

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
)

func TestSetGetClear(t *testing.T) {
	viper.Set("APP_ENV", "production")
	defer viper.Set("APP_ENV", "")

	rec := httptest.NewRecorder()
	Set(rec, "tok")
	c := rec.Result().Cookies()[0]
	assert.Equal(t, Name, c.Name)
	assert.Equal(t, "tok", c.Value)
	assert.True(t, c.HttpOnly)
	assert.True(t, c.Secure)
	assert.Equal(t, http.SameSiteStrictMode, c.SameSite)

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.AddCookie(c)
	assert.Equal(t, "tok", Get(req))

	rec = httptest.NewRecorder()
	Clear(rec)
	assert.True(t, rec.Result().Cookies()[0].MaxAge < 0)
}

func TestCSRFHelpers(t *testing.T) {
	assert.True(t, IsSafeMethod(http.MethodGet))
	assert.False(t, IsSafeMethod(http.MethodPost))

	req := httptest.NewRequest(http.MethodPost, "/", nil)
	assert.False(t, HasCSRFHeader(req))
	req.Header.Set(CSRFHeader, CSRFHeaderValue)
	assert.True(t, HasCSRFHeader(req))
}

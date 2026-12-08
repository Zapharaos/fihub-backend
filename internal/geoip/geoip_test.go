package geoip

import (
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
)

func TestDB_CountryForIP_WithoutDatabase(t *testing.T) {
	db := &DB{}
	assert.False(t, db.IsLoaded())
	assert.Equal(t, "", db.CountryForIP("8.8.8.8"))
	assert.Equal(t, "", db.CountryForIP("not-an-ip"))
	assert.Equal(t, "", db.CountryForIP(""))
}

func TestDB_CountryForIP_DevCountry(t *testing.T) {
	viper.Set("GEOIP_DEV_COUNTRY", "fr")
	defer viper.Set("GEOIP_DEV_COUNTRY", "")

	db := &DB{}
	assert.Equal(t, "FR", db.CountryForIP("127.0.0.1"))
	assert.Equal(t, "FR", db.CountryForIP("::1"))
	assert.Equal(t, "FR", db.CountryForIP("172.18.0.1"))
	assert.Equal(t, "", db.CountryForIP("8.8.8.8"))
}

func TestDB_Open_Missing(t *testing.T) {
	db := &DB{}
	assert.Error(t, db.Open("does-not-exist.mmdb"))
	assert.False(t, db.IsLoaded())
	db.Close()
}

func TestDB_RealDatabase(t *testing.T) {
	db := &DB{}
	if err := db.Open("../../data/geoip/ip-to-country.mmdb"); err != nil {
		t.Skip("geoip database not available")
	}
	defer db.Close()
	assert.Equal(t, "US", db.CountryForIP("8.8.8.8"))
	assert.Equal(t, "FR", db.CountryForIP("212.27.48.10")) // Free (FR)
}

func TestGlobals(t *testing.T) {
	restore := ReplaceGlobals(&DB{})
	defer restore()
	assert.NotNil(t, R())
}

func TestInit(t *testing.T) {
	prev := R()
	defer ReplaceGlobals(prev)()

	t.Run("missing database disables the lookups", func(t *testing.T) {
		viper.Set("GEOIP_DB_PATH", "does-not-exist.mmdb")
		defer viper.Set("GEOIP_DB_PATH", "")
		db := Init()
		assert.NotNil(t, db)
		assert.False(t, db.IsLoaded())
		assert.Same(t, db, R())
	})

	t.Run("default path", func(t *testing.T) {
		viper.Set("GEOIP_DB_PATH", "")
		db := Init()
		assert.NotNil(t, db)
		db.Close()
	})

	t.Run("existing database", func(t *testing.T) {
		viper.Set("GEOIP_DB_PATH", "../../data/geoip/ip-to-country.mmdb")
		defer viper.Set("GEOIP_DB_PATH", "")
		db := Init()
		defer db.Close()
		if !db.IsLoaded() {
			t.Skip("geoip database not available")
		}
		assert.Equal(t, "US", db.CountryForIP("8.8.8.8"))
	})
}

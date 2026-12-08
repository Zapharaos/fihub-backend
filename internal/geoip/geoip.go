// Package geoip resolves the country of an IP address from a MaxMind-format database (.mmdb).
//
// The lookup is best effort and never fails a request: without database (or for an unknown address)
// the country is simply empty. Addresses are only used for the in-memory lookup.
package geoip

import (
	"net"
	"strings"
	"sync"

	"github.com/oschwald/maxminddb-golang"
	"github.com/spf13/viper"
	"go.uber.org/zap"
)

const (
	// DefaultDBPath is the database path used when GEOIP_DB_PATH is not configured
	DefaultDBPath = "data/geoip/ip-to-country.mmdb"
)

// countryRecord is the part of the database record that is read (iplocate / GeoLite2 country layouts)
type countryRecord struct {
	CountryCode string `maxminddb:"country_code"`
	Country     struct {
		ISOCode string `maxminddb:"iso_code"`
	} `maxminddb:"country"`
}

// Resolver looks the country of an IP address up
type Resolver interface {
	// CountryForIP returns the ISO 3166-1 alpha-2 country code of an IP address ("" when unknown)
	CountryForIP(ip string) string
}

// DB is a Resolver reading a MaxMind database
type DB struct {
	mu     sync.RWMutex
	reader *maxminddb.Reader
}

var (
	_globalMu sync.RWMutex
	_global   Resolver
)

// R is used to access the global resolver singleton (never nil: a disabled resolver is returned by default)
func R() Resolver {
	_globalMu.RLock()
	defer _globalMu.RUnlock()
	if _global == nil {
		return &DB{}
	}
	return _global
}

// ReplaceGlobals affects a new resolver to the global resolver singleton
func ReplaceGlobals(resolver Resolver) func() {
	_globalMu.Lock()
	defer _globalMu.Unlock()

	prev := _global
	_global = resolver
	return func() { ReplaceGlobals(prev) }
}

// Init loads the database configured by GEOIP_DB_PATH and installs it as the global resolver.
// A missing or unreadable database disables the lookups, nothing else is affected.
func Init() *DB {
	db := &DB{}
	path := viper.GetString("GEOIP_DB_PATH")
	if path == "" {
		path = DefaultDBPath
	}
	if err := db.Open(path); err != nil {
		zap.L().Warn("GeoIP database unavailable, the country of the sessions will be empty",
			zap.String("path", path), zap.Error(err))
	} else {
		zap.L().Info("GeoIP database loaded", zap.String("path", path))
	}
	ReplaceGlobals(db)
	return db
}

// Open loads a MaxMind database
func (d *DB) Open(path string) error {
	reader, err := maxminddb.Open(path)
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.reader != nil {
		_ = d.reader.Close()
	}
	d.reader = reader
	return nil
}

// Close releases the database file
func (d *DB) Close() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.reader != nil {
		_ = d.reader.Close()
		d.reader = nil
	}
}

// IsLoaded reports whether a database is loaded
func (d *DB) IsLoaded() bool {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.reader != nil
}

// CountryForIP implements Resolver.
// Loopback and private addresses (local development, docker networks) resolve to GEOIP_DEV_COUNTRY when set.
func (d *DB) CountryForIP(ip string) string {
	parsed := net.ParseIP(strings.TrimSpace(ip))
	if parsed == nil {
		return ""
	}
	if parsed.IsLoopback() || parsed.IsPrivate() {
		return strings.ToUpper(strings.TrimSpace(viper.GetString("GEOIP_DEV_COUNTRY")))
	}

	d.mu.RLock()
	reader := d.reader
	d.mu.RUnlock()
	if reader == nil {
		return ""
	}

	var record countryRecord
	if err := reader.Lookup(parsed, &record); err != nil {
		return ""
	}
	code := record.CountryCode
	if code == "" {
		code = record.Country.ISOCode
	}
	return strings.ToUpper(code)
}

package server

type Config struct {
	CORS        bool // Enable CORS
	Security    bool // Enable security headers and server middleware
	GatewayMode bool
	AllowOrigin string
	TrustProxy  bool // Trust X-Forwarded-For / X-Real-IP headers (only enable behind a trusted reverse proxy)
}

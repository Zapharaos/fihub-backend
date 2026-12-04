package server

type Config struct {
	CORS           bool // Enable CORS
	Security       bool // Enable security headers and server middleware
	GatewayMode    bool
	AllowOrigin    string
	TrustedProxies int // Number of trusted reverse proxies in front of the API (0 = use the TCP remote address)
}

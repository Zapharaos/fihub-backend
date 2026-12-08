package app

type keyContext string

const (
	// ContextKeyUserID is used as key to add the user ID in the request context
	ContextKeyUserID keyContext = "user"
	// ContextKeySessionID is used as key to add the session ID (jti) of the JWT in the request context
	ContextKeySessionID keyContext = "session"
	// ContextKeyPersonalAccessToken is set when the request is authenticated by a personal access token (MCP)
	ContextKeyPersonalAccessToken keyContext = "pat"
)

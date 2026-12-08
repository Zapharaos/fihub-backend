package mappers

import (
	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
)

// SessionFromProto converts an authpb.Session to a models.Session
func SessionFromProto(s *authpb.Session) models.Session {
	id, _ := uuid.Parse(s.GetId())
	return models.Session{
		ID:          id,
		UserAgent:   s.GetUserAgent(),
		IPAddress:   s.GetIpAddress(),
		CountryCode: s.GetCountryCode(),
		CreatedAt:   s.GetCreatedAt().AsTime(),
		LastSeenAt:  s.GetLastSeenAt().AsTime(),
		ExpiresAt:   s.GetExpiresAt().AsTime(),
		Current:     s.GetCurrent(),
	}
}

// SessionsFromProto converts authpb sessions to models.Session (never nil)
func SessionsFromProto(sessions []*authpb.Session) []models.Session {
	result := make([]models.Session, len(sessions))
	for i, s := range sessions {
		result[i] = SessionFromProto(s)
	}
	return result
}

// MCPTokenFromProto converts an authpb.MCPToken to a models.MCPToken
func MCPTokenFromProto(t *authpb.MCPToken) models.MCPToken {
	id, _ := uuid.Parse(t.GetId())
	return models.MCPToken{
		ID:         id,
		Name:       t.GetName(),
		CreatedAt:  t.GetCreatedAt().AsTime(),
		ExpiresAt:  optionalTime(t.GetExpiresAt()),
		LastUsedAt: optionalTime(t.GetLastUsedAt()),
		RevokedAt:  optionalTime(t.GetRevokedAt()),
	}
}

// MCPTokensFromProto converts authpb tokens to models.MCPToken (never nil)
func MCPTokensFromProto(tokens []*authpb.MCPToken) []models.MCPToken {
	result := make([]models.MCPToken, len(tokens))
	for i, t := range tokens {
		result[i] = MCPTokenFromProto(t)
	}
	return result
}

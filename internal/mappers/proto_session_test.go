package mappers

import (
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/gen/go/authpb"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func Test_SessionFromProto(t *testing.T) {
	id := uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	s := SessionFromProto(&authpb.Session{
		Id: id.String(), UserAgent: "ua", IpAddress: "1.1.1.1", CountryCode: "FR", Current: true,
		CreatedAt: timestamppb.New(now), LastSeenAt: timestamppb.New(now), ExpiresAt: timestamppb.New(now),
	})
	assert.Equal(t, id, s.ID)
	assert.Equal(t, "ua", s.UserAgent)
	assert.Equal(t, "FR", s.CountryCode)
	assert.True(t, s.Current)
	assert.True(t, now.Equal(s.ExpiresAt))
}

func Test_SessionsFromProto(t *testing.T) {
	result := SessionsFromProto([]*authpb.Session{{Id: uuid.NewString()}, {Id: uuid.NewString()}})
	assert.Len(t, result, 2)
	assert.NotNil(t, SessionsFromProto(nil))
}

func Test_MCPTokenFromProto(t *testing.T) {
	id := uuid.New()
	now := time.Now().UTC().Truncate(time.Second)
	token := MCPTokenFromProto(&authpb.MCPToken{
		Id: id.String(), Name: "n", CreatedAt: timestamppb.New(now), ExpiresAt: timestamppb.New(now),
	})
	assert.Equal(t, id, token.ID)
	assert.Equal(t, "n", token.Name)
	assert.NotNil(t, token.ExpiresAt)
	assert.Nil(t, token.LastUsedAt)
	assert.Nil(t, token.RevokedAt)
}

func Test_MCPTokensFromProto(t *testing.T) {
	result := MCPTokensFromProto([]*authpb.MCPToken{{Id: uuid.NewString()}})
	assert.Len(t, result, 1)
	assert.NotNil(t, MCPTokensFromProto(nil))
}

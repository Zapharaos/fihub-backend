package grpcutil

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"google.golang.org/grpc/metadata"
)

func TestCheckInternalToken(t *testing.T) {
	const token = "0123456789abcdef0123456789abcdef"

	assert.Error(t, checkInternalToken(context.Background(), token), "no metadata")

	bad := metadata.NewIncomingContext(context.Background(), metadata.Pairs(internalTokenMetadataKey, "wrong"))
	assert.Error(t, checkInternalToken(bad, token), "wrong token")

	good := metadata.NewIncomingContext(context.Background(), metadata.Pairs(internalTokenMetadataKey, token))
	assert.NoError(t, checkInternalToken(good, token), "valid token")
}

func TestWithInternalTokenOverridesPropagatedValue(t *testing.T) {
	ctx := metadata.NewOutgoingContext(context.Background(), metadata.Pairs(internalTokenMetadataKey, "spoofed", "user_id", "u1"))
	ctx = withInternalToken(ctx, "real")
	md, _ := metadata.FromOutgoingContext(ctx)
	assert.Equal(t, []string{"real"}, md.Get(internalTokenMetadataKey))
	assert.Equal(t, []string{"u1"}, md.Get("user_id"))
}

func TestIsExemptMethod(t *testing.T) {
	assert.True(t, isExemptMethod("/grpc.health.v1.Health/Check"))
	assert.False(t, isExemptMethod("/transaction.TransactionService/GetTransaction"))
}

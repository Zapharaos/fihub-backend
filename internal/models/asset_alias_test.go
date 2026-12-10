package models

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNormalizeAssetAlias(t *testing.T) {
	alias, err := NormalizeAssetAlias("  PEA S&P 500 ")
	assert.NoError(t, err)
	assert.Equal(t, "PEA S&P 500", alias)

	alias, err = NormalizeAssetAlias("   ")
	assert.NoError(t, err)
	assert.Equal(t, "", alias, "blank removes the alias")

	_, err = NormalizeAssetAlias(strings.Repeat("é", AssetAliasMaxLength+1))
	assert.ErrorIs(t, err, ErrAssetAliasInvalid)
}

func TestTransactionTypeBase(t *testing.T) {
	assert.Equal(t, StakingReward, SAVEBACK.Base())
	assert.Equal(t, BUY, RoundUp.Base())
	assert.Equal(t, BUY, SavingsPlan.Base())
	assert.Equal(t, SELL, SELL.Base())
	for _, typ := range []TransactionType{SAVEBACK, RoundUp, SavingsPlan} {
		ok, err := typ.IsValid()
		assert.True(t, ok)
		assert.NoError(t, err)
	}
}

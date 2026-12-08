package service

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/test/mocks"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func useStrictAccounts(t *testing.T) *fakeAccounts {
	t.Helper()
	f := newFakeAccounts(true)
	restore := repositories.ReplaceAccountGlobals(f)
	t.Cleanup(restore)
	return f
}

func TestAccountsAreScopedByUser(t *testing.T) {
	s := &Service{}
	accounts := useStrictAccounts(t)
	owner, intruder := uuid.New(), uuid.New()
	account := accounts.add(owner)
	ctx := context.Background()
	id := account.ID.String()

	_, err := s.GetAccount(ctx, &transactionpb.GetAccountRequest{UserId: owner.String(), Id: id})
	require.NoError(t, err)

	_, err = s.GetAccount(ctx, &transactionpb.GetAccountRequest{UserId: intruder.String(), Id: id})
	assertCode(t, codes.NotFound, err)
	assert.Equal(t, "account-not-found", status.Convert(err).Message())

	_, err = s.UpdateAccount(ctx, &transactionpb.UpdateAccountRequest{UserId: intruder.String(), Id: id,
		Input: &transactionpb.AccountInput{Name: "hijack", Type: "other"}})
	assertCode(t, codes.NotFound, err)

	_, err = s.DeleteAccount(ctx, &transactionpb.DeleteAccountRequest{UserId: intruder.String(), Id: id, Cascade: true})
	assertCode(t, codes.NotFound, err)

	_, err = s.SetAccountCredentials(ctx, &transactionpb.SetAccountCredentialsRequest{UserId: intruder.String(), AccountId: id,
		Kind: "api_key", ApiKey: "AAAABBBBCCCC", ApiSecret: "secret"})
	assertCode(t, codes.NotFound, err)
	_, err = s.GetAccountCredentials(ctx, &transactionpb.GetAccountCredentialsRequest{UserId: intruder.String(), AccountId: id})
	assertCode(t, codes.NotFound, err)
	_, err = s.DeleteAccountCredentials(ctx, &transactionpb.DeleteAccountCredentialsRequest{UserId: intruder.String(), AccountId: id})
	assertCode(t, codes.NotFound, err)

	// a transaction cannot be created in another user's account
	input := validProtoInput()
	input.AccountId = id
	_, err = s.CreateTransaction(ctx, &transactionpb.CreateTransactionRequest{UserId: intruder.String(), Input: input})
	assertCode(t, codes.NotFound, err)

	list, err := s.ListAccounts(ctx, &transactionpb.ListAccountsRequest{UserId: intruder.String()})
	require.NoError(t, err)
	assert.Empty(t, list.GetAccounts())
}

func TestCreateAccount(t *testing.T) {
	s := &Service{}
	useStrictAccounts(t)
	user := uuid.New()
	ctx := context.Background()
	input := &transactionpb.AccountInput{BrokerId: uuid.NewString(), Name: " PEA ", Type: "BROKERAGE"}

	resp, err := s.CreateAccount(ctx, &transactionpb.CreateAccountRequest{UserId: user.String(), Input: input})
	require.NoError(t, err)
	assert.Equal(t, "PEA", resp.GetAccount().GetName())
	assert.Equal(t, "brokerage", resp.GetAccount().GetType())
	assert.Equal(t, "EUR", resp.GetAccount().GetCurrency())

	_, err = s.CreateAccount(ctx, &transactionpb.CreateAccountRequest{UserId: user.String(), Input: input})
	assertCode(t, codes.Aborted, err)
	assert.Equal(t, "account-name-used", status.Convert(err).Message())

	for name, in := range map[string]*transactionpb.AccountInput{
		"account-name-invalid": {BrokerId: uuid.NewString(), Name: "", Type: "bank"},
		"account-type-invalid": {BrokerId: uuid.NewString(), Name: "x", Type: "nope"},
		"broker-invalid":       {Name: "x", Type: "bank"},
		"currency-invalid":     {BrokerId: uuid.NewString(), Name: "x", Type: "bank", Currency: "euro!"},
	} {
		_, err := s.CreateAccount(ctx, &transactionpb.CreateAccountRequest{UserId: user.String(), Input: in})
		assertCode(t, codes.InvalidArgument, err)
		assert.Equal(t, name, status.Convert(err).Message())
	}
}

func TestAccountCredentials(t *testing.T) {
	s := &Service{}
	accounts := useStrictAccounts(t)
	owner := uuid.New()
	account := accounts.add(owner)
	ctx := context.Background()
	const apiKey, apiSecret = "PUBLICKEY-1234", "VERY-SECRET-VALUE"

	_, err := s.SetAccountCredentials(ctx, &transactionpb.SetAccountCredentialsRequest{UserId: owner.String(), AccountId: account.ID.String(), Kind: "api_key", ApiKey: apiKey})
	assertCode(t, codes.InvalidArgument, err)
	assert.Equal(t, "credentials-invalid", status.Convert(err).Message())

	resp, err := s.SetAccountCredentials(ctx, &transactionpb.SetAccountCredentialsRequest{UserId: owner.String(),
		AccountId: account.ID.String(), Kind: "api_key", ApiKey: apiKey, ApiSecret: apiSecret, Passphrase: "pass"})
	require.NoError(t, err)
	assert.True(t, resp.GetHasCredentials())
	assert.Equal(t, "••••1234", resp.GetHint())
	assert.NotContains(t, resp.String(), apiSecret)

	stored, ok, err := accounts.GetCredentials(account.ID)
	require.NoError(t, err)
	require.True(t, ok)
	assert.False(t, bytes.Contains(stored.EncryptedPayload, []byte(apiSecret)))
	assert.Equal(t, 1, stored.KeyVersion)

	decrypted, err := DecryptAccountCredentials(stored)
	require.NoError(t, err)
	assert.Equal(t, apiSecret, decrypted.APISecret)
	assert.NotContains(t, decrypted.String(), apiSecret)

	// altered ciphertext, or ciphertext moved to another account, cannot be decrypted
	altered := stored
	altered.EncryptedPayload = append([]byte(nil), stored.EncryptedPayload...)
	altered.EncryptedPayload[0] ^= 1
	_, err = DecryptAccountCredentials(altered)
	assert.Error(t, err)
	moved := stored
	moved.AccountID = uuid.New()
	_, err = DecryptAccountCredentials(moved)
	assert.Error(t, err)

	get, err := s.GetAccountCredentials(ctx, &transactionpb.GetAccountCredentialsRequest{UserId: owner.String(), AccountId: account.ID.String()})
	require.NoError(t, err)
	assert.True(t, get.GetHasCredentials())
	assert.Equal(t, "api_key", get.GetKind())
	assert.NotContains(t, get.String(), apiSecret)

	_, err = s.DeleteAccountCredentials(ctx, &transactionpb.DeleteAccountCredentialsRequest{UserId: owner.String(), AccountId: account.ID.String()})
	require.NoError(t, err)
	get, err = s.GetAccountCredentials(ctx, &transactionpb.GetAccountCredentialsRequest{UserId: owner.String(), AccountId: account.ID.String()})
	require.NoError(t, err)
	assert.False(t, get.GetHasCredentials())
}

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "internal", "importer", "testdata", name))
	require.NoError(t, err)
	return data
}

func TestPreviewImport(t *testing.T) {
	s := &Service{}
	accounts := useStrictAccounts(t)
	owner, intruder := uuid.New(), uuid.New()
	account := accounts.add(owner)
	ctx := context.Background()
	file := readTestdata(t, "binance_trades.csv")

	t.Run("another user's account", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		ir := mocks.NewImportsRepository(ctrl) // no call expected
		t.Cleanup(repositories.ReplaceImportGlobals(ir))
		_, err := s.PreviewImport(ctx, &transactionpb.PreviewImportRequest{UserId: intruder.String(), AccountId: account.ID.String(), File: file, Filename: "t.csv"})
		assertCode(t, codes.NotFound, err)
	})

	t.Run("auto detection", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		ir := mocks.NewImportsRepository(ctrl)
		t.Cleanup(repositories.ReplaceImportGlobals(ir))
		existingID := ""
		ir.EXPECT().ExistingExternalIDs(account.ID, gomock.Any()).DoAndReturn(func(_ uuid.UUID, ids []string) (map[string]bool, error) {
			existingID = ids[1]
			return map[string]bool{ids[1]: true}, nil
		})
		btc := uuid.New()
		ir.EXPECT().ResolveAsset("BTC", gomock.Nil()).Return(btc, true, nil)
		ir.EXPECT().ResolveAsset("ETH", gomock.Nil()).Return(uuid.Nil, false, nil)
		ir.EXPECT().SavePreview(owner, gomock.Any()).Return(nil)

		resp, err := s.PreviewImport(ctx, &transactionpb.PreviewImportRequest{UserId: owner.String(), AccountId: account.ID.String(),
			Preset: "auto", File: file, Filename: `C:\fakepath\trades.csv`})
		require.NoError(t, err)
		var preview models.ImportPreview
		require.NoError(t, json.Unmarshal(resp.GetPreviewJson(), &preview))
		assert.Equal(t, "binance_trades", preview.Preset)
		assert.Equal(t, "binance_trades", *preview.DetectedPreset)
		assert.Equal(t, "trades.csv", preview.Filename)
		assert.Equal(t, models.ImportSummary{Total: 3, New: 1, Duplicate: 1, Error: 1, AssetsToCreate: 0}, preview.Summary)
		assert.Equal(t, models.ImportRowNew, preview.Rows[0].Status)
		assert.Equal(t, btc, *preview.Rows[0].Transaction.AssetID)
		assert.Equal(t, existingID, preview.Rows[1].ExternalID)
		assert.Equal(t, models.ImportRowDuplicate, preview.Rows[1].Status)
		assert.Nil(t, preview.Rows[1].Transaction.AssetID)
		assert.Equal(t, models.ImportRowError, preview.Rows[2].Status)
	})

	t.Run("preset not detected", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		t.Cleanup(repositories.ReplaceImportGlobals(mocks.NewImportsRepository(ctrl)))
		_, err := s.PreviewImport(ctx, &transactionpb.PreviewImportRequest{UserId: owner.String(), AccountId: account.ID.String(),
			File: []byte("a;b\n1;2\n"), Filename: "x.csv"})
		assertCode(t, codes.InvalidArgument, err)
		assert.Equal(t, "preset-not-detected", status.Convert(err).Message())
	})

	t.Run("generic without mapping exposes the columns", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		ir := mocks.NewImportsRepository(ctrl)
		t.Cleanup(repositories.ReplaceImportGlobals(ir))
		ir.EXPECT().ExistingExternalIDs(account.ID, gomock.Any()).Return(map[string]bool{}, nil)
		ir.EXPECT().SavePreview(owner, gomock.Any()).Return(nil)
		resp, err := s.PreviewImport(ctx, &transactionpb.PreviewImportRequest{UserId: owner.String(), AccountId: account.ID.String(),
			Preset: "generic", File: []byte("a;b\n1;2\n"), Filename: "x.csv"})
		require.NoError(t, err)
		var preview models.ImportPreview
		require.NoError(t, json.Unmarshal(resp.GetPreviewJson(), &preview))
		assert.Equal(t, []string{"a", "b"}, preview.Columns)
		assert.Equal(t, []string{"mapping-required"}, preview.Rows[0].Errors)
	})

	t.Run("generic with an invalid mapping", func(t *testing.T) {
		_, err := s.PreviewImport(ctx, &transactionpb.PreviewImportRequest{UserId: owner.String(), AccountId: account.ID.String(),
			Preset: "generic", File: []byte("a;b\n1;2\n"), Filename: "x.csv", MappingJson: []byte(`{"date":"zzz"}`)})
		assertCode(t, codes.InvalidArgument, err)
		assert.Equal(t, "mapping-invalid", status.Convert(err).Message())
	})

	t.Run("unknown preset", func(t *testing.T) {
		_, err := s.PreviewImport(ctx, &transactionpb.PreviewImportRequest{UserId: owner.String(), AccountId: account.ID.String(),
			Preset: "nope", File: file, Filename: "x.csv"})
		assertCode(t, codes.InvalidArgument, err)
		assert.Equal(t, "preset-invalid", status.Convert(err).Message())
	})
}

func TestCommitImportAndDelete(t *testing.T) {
	s := &Service{}
	ctx := context.Background()
	user, importID := uuid.New(), uuid.New()

	cases := []struct {
		name    string
		err     error
		code    codes.Code
		message string
	}{
		{"committed twice", models.ErrImportAlreadyCommitted, codes.Aborted, "import-already-committed"},
		{"unknown, expired or another user's", models.ErrImportNotFound, codes.NotFound, "import-not-found"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctrl := gomock.NewController(t)
			ir := mocks.NewImportsRepository(ctrl)
			t.Cleanup(repositories.ReplaceImportGlobals(ir))
			ir.EXPECT().Commit(user, importID, gomock.Any(), gomock.Any()).Return(models.ImportResult{}, c.err)
			_, err := s.CommitImport(ctx, &transactionpb.CommitImportRequest{UserId: user.String(), ImportId: importID.String()})
			assertCode(t, c.code, err)
			assert.Equal(t, c.message, status.Convert(err).Message())
		})
	}

	t.Run("success", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		ir := mocks.NewImportsRepository(ctrl)
		t.Cleanup(repositories.ReplaceImportGlobals(ir))
		ir.EXPECT().Commit(user, importID, map[int]bool{3: true}, gomock.Any()).DoAndReturn(
			func(_, _ uuid.UUID, _ map[int]bool, assetTypeOf func(string) models.AssetType) (models.ImportResult, error) {
				assert.Equal(t, models.AssetCrypto, assetTypeOf("ledger_live"))
				assert.Equal(t, models.AssetOther, assetTypeOf("trade_republic"))
				return models.ImportResult{ID: importID, Imported: 2, Skipped: 1}, nil
			})
		resp, err := s.CommitImport(ctx, &transactionpb.CommitImportRequest{UserId: user.String(), ImportId: importID.String(), SkipLines: []int32{3}})
		require.NoError(t, err)
		assert.Equal(t, int32(2), resp.GetImported())
	})

	t.Run("delete", func(t *testing.T) {
		ctrl := gomock.NewController(t)
		ir := mocks.NewImportsRepository(ctrl)
		t.Cleanup(repositories.ReplaceImportGlobals(ir))
		ir.EXPECT().Delete(user, importID).Return(int64(4), nil)
		ir.EXPECT().List(user, 1, models.DefaultImportPageSize).Return([]models.ImportRecord{{ID: importID}}, int64(1), nil)
		resp, err := s.DeleteImport(ctx, &transactionpb.DeleteImportRequest{UserId: user.String(), ImportId: importID.String()})
		require.NoError(t, err)
		assert.Equal(t, int32(4), resp.GetDeleted())
		list, err := s.ListImports(ctx, &transactionpb.ListImportsRequest{UserId: user.String()})
		require.NoError(t, err)
		assert.Len(t, list.GetImports(), 1)
	})
}

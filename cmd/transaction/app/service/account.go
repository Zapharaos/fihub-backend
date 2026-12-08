package service

import (
	"context"
	"encoding/json"

	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// parseIDs parses the user id and a resource id of a request (InvalidArgument status on failure)
func parseIDs(userID, id, resource string) (uuid.UUID, uuid.UUID, error) {
	user, err := uuid.Parse(userID)
	if err != nil {
		return uuid.Nil, uuid.Nil, status.Error(codes.InvalidArgument, "Invalid user ID")
	}
	resourceID, err := uuid.Parse(id)
	if err != nil {
		return uuid.Nil, uuid.Nil, status.Error(codes.InvalidArgument, "Invalid "+resource+" ID")
	}
	return user, resourceID, nil
}

// getOwnedAccount returns an account of the user (NotFound status for another user's account)
func getOwnedAccount(userID, accountID uuid.UUID) (models.Account, error) {
	account, ok, err := repositories.Accounts().Get(userID, accountID)
	if err != nil {
		zap.L().Error("Get account", zap.String("account_id", accountID.String()), zap.Error(err))
		return models.Account{}, status.Error(codes.Internal, "Failed to get account")
	}
	if !ok {
		return models.Account{}, status.Error(codes.NotFound, models.ErrAccountNotFound.Error())
	}
	return account, nil
}

// CreateAccount implements the CreateAccount RPC method.
func (s *Service) CreateAccount(ctx context.Context, req *transactionpb.CreateAccountRequest) (*transactionpb.AccountResponse, error) {
	userID, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return &transactionpb.AccountResponse{}, status.Error(codes.InvalidArgument, "Invalid user ID")
	}
	input := mappers.AccountInputFromProto(req.GetInput())
	input.Normalize()
	if ok, err := input.IsValid(true); !ok {
		return &transactionpb.AccountResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}

	accountID, err := repositories.Accounts().Create(userID, input)
	if err != nil {
		zap.L().Warn("Create account", zap.Error(err))
		return &transactionpb.AccountResponse{}, writeErrorStatus(err, "Failed to create account")
	}
	account, err := getOwnedAccount(userID, accountID)
	if err != nil {
		return &transactionpb.AccountResponse{}, err
	}
	return &transactionpb.AccountResponse{Account: mappers.AccountToProto(account)}, nil
}

// GetAccount implements the GetAccount RPC method.
func (s *Service) GetAccount(ctx context.Context, req *transactionpb.GetAccountRequest) (*transactionpb.AccountResponse, error) {
	userID, accountID, err := parseIDs(req.GetUserId(), req.GetId(), "account")
	if err != nil {
		return &transactionpb.AccountResponse{}, err
	}
	account, err := getOwnedAccount(userID, accountID)
	if err != nil {
		return &transactionpb.AccountResponse{}, err
	}
	return &transactionpb.AccountResponse{Account: mappers.AccountToProto(account)}, nil
}

// UpdateAccount implements the UpdateAccount RPC method (the broker cannot be changed).
func (s *Service) UpdateAccount(ctx context.Context, req *transactionpb.UpdateAccountRequest) (*transactionpb.AccountResponse, error) {
	userID, accountID, err := parseIDs(req.GetUserId(), req.GetId(), "account")
	if err != nil {
		return &transactionpb.AccountResponse{}, err
	}
	input := mappers.AccountInputFromProto(req.GetInput())
	input.Normalize()
	if ok, err := input.IsValid(false); !ok {
		return &transactionpb.AccountResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}

	if err := repositories.Accounts().Update(userID, accountID, input); err != nil {
		zap.L().Warn("Update account", zap.String("account_id", accountID.String()), zap.Error(err))
		return &transactionpb.AccountResponse{}, writeErrorStatus(err, "Failed to update account")
	}
	account, err := getOwnedAccount(userID, accountID)
	if err != nil {
		return &transactionpb.AccountResponse{}, err
	}
	return &transactionpb.AccountResponse{Account: mappers.AccountToProto(account)}, nil
}

// DeleteAccount implements the DeleteAccount RPC method.
func (s *Service) DeleteAccount(ctx context.Context, req *transactionpb.DeleteAccountRequest) (*transactionpb.DeleteAccountResponse, error) {
	userID, accountID, err := parseIDs(req.GetUserId(), req.GetId(), "account")
	if err != nil {
		return &transactionpb.DeleteAccountResponse{}, err
	}
	if err := repositories.Accounts().Delete(userID, accountID, req.GetCascade()); err != nil {
		zap.L().Warn("Delete account", zap.String("account_id", accountID.String()), zap.Error(err))
		return &transactionpb.DeleteAccountResponse{}, writeErrorStatus(err, "Failed to delete account")
	}
	return &transactionpb.DeleteAccountResponse{}, nil
}

// ListAccounts implements the ListAccounts RPC method.
func (s *Service) ListAccounts(ctx context.Context, req *transactionpb.ListAccountsRequest) (*transactionpb.ListAccountsResponse, error) {
	userID, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return &transactionpb.ListAccountsResponse{}, status.Error(codes.InvalidArgument, "Invalid user ID")
	}
	filter := models.AccountFilter{UserID: userID, Archived: req.Archived}
	if req.GetBrokerId() != "" {
		if filter.BrokerID, err = uuid.Parse(req.GetBrokerId()); err != nil {
			return &transactionpb.ListAccountsResponse{}, status.Error(codes.InvalidArgument, models.ErrBrokerInvalid.Error())
		}
	}
	accounts, err := repositories.Accounts().List(filter)
	if err != nil {
		zap.L().Error("List accounts", zap.Error(err))
		return &transactionpb.ListAccountsResponse{}, status.Error(codes.Internal, "Failed to list accounts")
	}
	return &transactionpb.ListAccountsResponse{Accounts: mappers.AccountsToProto(accounts)}, nil
}

// credentialsPayload is the encrypted content of api key credentials
type credentialsPayload struct {
	APIKey     string `json:"api_key"`
	APISecret  string `json:"api_secret"`
	Passphrase string `json:"passphrase,omitempty"`
}

// SetAccountCredentials implements the SetAccountCredentials RPC method.
// The secrets are encrypted (envelope encryption bound to the account id) and never logged nor returned.
func (s *Service) SetAccountCredentials(ctx context.Context, req *transactionpb.SetAccountCredentialsRequest) (*transactionpb.AccountCredentialsResponse, error) {
	userID, accountID, err := parseIDs(req.GetUserId(), req.GetAccountId(), "account")
	if err != nil {
		return &transactionpb.AccountCredentialsResponse{}, err
	}
	input := models.CredentialsInput{Kind: req.GetKind(), APIKey: req.GetApiKey(), APISecret: req.GetApiSecret(), Passphrase: req.GetPassphrase()}
	input.Normalize()
	if ok, err := input.IsValid(); !ok {
		return &transactionpb.AccountCredentialsResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}
	if _, err := getOwnedAccount(userID, accountID); err != nil {
		return &transactionpb.AccountCredentialsResponse{}, err
	}

	keyring := crypto.K()
	if keyring == nil {
		zap.L().Error("Encryption keyring is not configured")
		return &transactionpb.AccountCredentialsResponse{}, status.Error(codes.Internal, "Failed to store credentials")
	}
	plaintext, err := json.Marshal(credentialsPayload{APIKey: input.APIKey, APISecret: input.APISecret, Passphrase: input.Passphrase})
	if err != nil {
		return &transactionpb.AccountCredentialsResponse{}, status.Error(codes.Internal, "Failed to store credentials")
	}
	env, err := keyring.Encrypt(plaintext, []byte(accountID.String()))
	for i := range plaintext {
		plaintext[i] = 0
	}
	if err != nil {
		zap.L().Error("Encrypt credentials", zap.String("account_id", accountID.String()))
		return &transactionpb.AccountCredentialsResponse{}, status.Error(codes.Internal, "Failed to store credentials")
	}

	hint := input.Hint()
	updatedAt, err := repositories.Accounts().UpsertCredentials(repositories.StoredCredentials{
		AccountID:        accountID,
		Kind:             input.Kind,
		EncryptedPayload: env.Ciphertext,
		PayloadNonce:     env.Nonce,
		EncryptedDEK:     env.EncryptedDEK,
		DEKNonce:         env.DEKNonce,
		KeyVersion:       env.KeyVersion,
		Hint:             hint,
	})
	if err != nil {
		zap.L().Error("Store credentials", zap.String("account_id", accountID.String()), zap.Error(err))
		return &transactionpb.AccountCredentialsResponse{}, status.Error(codes.Internal, "Failed to store credentials")
	}
	return mappers.CredentialsStatusToProto(models.CredentialsStatus{
		HasCredentials: true, Kind: input.Kind, Hint: hint, UpdatedAt: &updatedAt,
	}), nil
}

// GetAccountCredentials implements the GetAccountCredentials RPC method (never returns the secret).
func (s *Service) GetAccountCredentials(ctx context.Context, req *transactionpb.GetAccountCredentialsRequest) (*transactionpb.AccountCredentialsResponse, error) {
	userID, accountID, err := parseIDs(req.GetUserId(), req.GetAccountId(), "account")
	if err != nil {
		return &transactionpb.AccountCredentialsResponse{}, err
	}
	if _, err := getOwnedAccount(userID, accountID); err != nil {
		return &transactionpb.AccountCredentialsResponse{}, err
	}
	stored, ok, err := repositories.Accounts().GetCredentials(accountID)
	if err != nil {
		zap.L().Error("Get credentials", zap.String("account_id", accountID.String()), zap.Error(err))
		return &transactionpb.AccountCredentialsResponse{}, status.Error(codes.Internal, "Failed to get credentials")
	}
	if !ok {
		return &transactionpb.AccountCredentialsResponse{HasCredentials: false}, nil
	}
	updatedAt := stored.UpdatedAt
	return mappers.CredentialsStatusToProto(models.CredentialsStatus{
		HasCredentials: true, Kind: stored.Kind, Hint: stored.Hint, UpdatedAt: &updatedAt,
	}), nil
}

// DeleteAccountCredentials implements the DeleteAccountCredentials RPC method.
func (s *Service) DeleteAccountCredentials(ctx context.Context, req *transactionpb.DeleteAccountCredentialsRequest) (*transactionpb.DeleteAccountCredentialsResponse, error) {
	userID, accountID, err := parseIDs(req.GetUserId(), req.GetAccountId(), "account")
	if err != nil {
		return &transactionpb.DeleteAccountCredentialsResponse{}, err
	}
	if _, err := getOwnedAccount(userID, accountID); err != nil {
		return &transactionpb.DeleteAccountCredentialsResponse{}, err
	}
	if err := repositories.Accounts().DeleteCredentials(accountID); err != nil {
		zap.L().Error("Delete credentials", zap.String("account_id", accountID.String()), zap.Error(err))
		return &transactionpb.DeleteAccountCredentialsResponse{}, status.Error(codes.Internal, "Failed to delete credentials")
	}
	return &transactionpb.DeleteAccountCredentialsResponse{}, nil
}

// DecryptAccountCredentials returns the decrypted credentials of an account (phase 2 synchronization).
// The result must never be logged.
func DecryptAccountCredentials(stored repositories.StoredCredentials) (models.CredentialsInput, error) {
	keyring := crypto.K()
	if keyring == nil {
		return models.CredentialsInput{}, crypto.ErrMissingKey
	}
	plaintext, err := keyring.Decrypt(crypto.Envelope{
		Ciphertext:   stored.EncryptedPayload,
		Nonce:        stored.PayloadNonce,
		EncryptedDEK: stored.EncryptedDEK,
		DEKNonce:     stored.DEKNonce,
		KeyVersion:   stored.KeyVersion,
	}, []byte(stored.AccountID.String()))
	if err != nil {
		return models.CredentialsInput{}, err
	}
	var payload credentialsPayload
	err = json.Unmarshal(plaintext, &payload)
	for i := range plaintext {
		plaintext[i] = 0
	}
	if err != nil {
		return models.CredentialsInput{}, crypto.ErrDecrypt
	}
	return models.CredentialsInput{Kind: stored.Kind, APIKey: payload.APIKey, APISecret: payload.APISecret, Passphrase: payload.Passphrase}, nil
}

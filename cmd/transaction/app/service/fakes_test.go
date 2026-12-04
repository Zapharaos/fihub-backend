package service

import (
	"os"
	"sync"
	"testing"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"github.com/Zapharaos/fihub-backend/internal/crypto"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
)

// fakeAccounts is an in-memory AccountRepository scoped by user like the postgres implementation.
// Get of an unknown (user, account) pair returns a default account owned by the user, unless strict is set.
type fakeAccounts struct {
	mu          sync.Mutex
	strict      bool
	accounts    map[uuid.UUID]models.Account
	credentials map[uuid.UUID]repositories.StoredCredentials
}

func newFakeAccounts(strict bool) *fakeAccounts {
	return &fakeAccounts{strict: strict, accounts: map[uuid.UUID]models.Account{}, credentials: map[uuid.UUID]repositories.StoredCredentials{}}
}

func (f *fakeAccounts) add(userID uuid.UUID) models.Account {
	f.mu.Lock()
	defer f.mu.Unlock()
	a := models.Account{ID: uuid.New(), UserID: userID, BrokerID: uuid.New(), Name: "acc-" + uuid.NewString()[:8],
		Type: models.AccountTypeExchange, Currency: "EUR"}
	f.accounts[a.ID] = a
	return a
}

func (f *fakeAccounts) Create(userID uuid.UUID, input models.AccountInput) (uuid.UUID, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.accounts {
		if a.UserID == userID && a.Name == input.Name {
			return uuid.Nil, models.ErrAccountExists
		}
	}
	a := models.Account{ID: uuid.New(), UserID: userID, BrokerID: input.BrokerID, Name: input.Name, Type: input.Type, Currency: input.Currency}
	f.accounts[a.ID] = a
	return a.ID, nil
}

func (f *fakeAccounts) Get(userID, accountID uuid.UUID) (models.Account, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.accounts[accountID]
	if ok {
		if a.UserID != userID {
			return models.Account{}, false, nil
		}
		_, a.HasCredentials = f.credentials[accountID]
		return a, true, nil
	}
	if f.strict {
		return models.Account{}, false, nil
	}
	return models.Account{ID: accountID, UserID: userID, BrokerID: uuid.New(), Currency: "EUR"}, true, nil
}

func (f *fakeAccounts) Update(userID, accountID uuid.UUID, input models.AccountInput) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.accounts[accountID]
	if !ok || a.UserID != userID {
		return models.ErrAccountNotFound
	}
	a.Name, a.Type, a.Currency, a.Archived = input.Name, input.Type, input.Currency, input.Archived
	f.accounts[accountID] = a
	return nil
}

func (f *fakeAccounts) Delete(userID, accountID uuid.UUID, cascade bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.accounts[accountID]
	if !ok || a.UserID != userID {
		return models.ErrAccountNotFound
	}
	delete(f.accounts, accountID)
	return nil
}

func (f *fakeAccounts) List(filter models.AccountFilter) ([]models.Account, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	result := []models.Account{}
	for _, a := range f.accounts {
		if a.UserID == filter.UserID {
			result = append(result, a)
		}
	}
	return result, nil
}

func (f *fakeAccounts) UpsertCredentials(c repositories.StoredCredentials) (time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c.UpdatedAt = time.Now().UTC()
	f.credentials[c.AccountID] = c
	return c.UpdatedAt, nil
}

func (f *fakeAccounts) GetCredentials(accountID uuid.UUID) (repositories.StoredCredentials, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	c, ok := f.credentials[accountID]
	return c, ok, nil
}

func (f *fakeAccounts) DeleteCredentials(accountID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.credentials, accountID)
	return nil
}

func TestMain(m *testing.M) {
	// transaction tests resolve any account as owned by the caller
	repositories.ReplaceAccountGlobals(newFakeAccounts(false))
	key, err := crypto.GenerateKey()
	if err != nil {
		panic(err)
	}
	ring, err := crypto.NewKeyring(1, map[int][]byte{1: key})
	if err != nil {
		panic(err)
	}
	crypto.ReplaceGlobals(ring)
	os.Exit(m.Run())
}

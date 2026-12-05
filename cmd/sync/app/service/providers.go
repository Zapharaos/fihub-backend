package service

import (
	"time"

	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/sync/binance"
	"github.com/Zapharaos/fihub-backend/internal/sync/bitcoin"
	"github.com/Zapharaos/fihub-backend/internal/sync/connector"
	"github.com/Zapharaos/fihub-backend/internal/sync/ethereum"
)

// ProvidersConfig configures the connectors
type ProvidersConfig struct {
	BinanceBaseURL      string
	BinanceHistoryStart time.Time
	EsploraBaseURL      string
	EtherscanBaseURL    string
	// EtherscanAPIKey is required by the ethereum provider (unavailable when empty)
	EtherscanAPIKey string
}

// NewRegistry builds the providers registry. The bank aggregator is listed but not implemented yet.
func NewRegistry(cfg ProvidersConfig) *connector.Registry {
	var eth connector.Connector
	if cfg.EtherscanAPIKey != "" {
		eth = ethereum.New(cfg.EtherscanBaseURL, cfg.EtherscanAPIKey, nil)
	}
	return connector.NewRegistry(
		connector.ProviderInfo{
			SyncProvider: models.SyncProvider{
				ID: connector.ProviderBinance, Name: "Binance", AccountTypes: []models.AccountType{models.AccountTypeExchange},
				Config: models.SyncProviderConfig{NeedsCredentials: true},
			},
			Connector: binance.New(cfg.BinanceBaseURL, cfg.BinanceHistoryStart, nil),
		},
		connector.ProviderInfo{
			SyncProvider: models.SyncProvider{
				ID: connector.ProviderBitcoin, Name: "Bitcoin", AccountTypes: []models.AccountType{models.AccountTypeWallet},
				Config: models.SyncProviderConfig{NeedsAddresses: true},
			},
			Connector: bitcoin.New(cfg.EsploraBaseURL, nil),
		},
		connector.ProviderInfo{
			SyncProvider: models.SyncProvider{
				ID: connector.ProviderEthereum, Name: "Ethereum (EVM)", AccountTypes: []models.AccountType{models.AccountTypeWallet},
				Config: models.SyncProviderConfig{NeedsAddresses: true},
			},
			Connector: eth,
		},
		connector.ProviderInfo{
			SyncProvider: models.SyncProvider{
				ID: connector.ProviderBank, Name: "Bank aggregator (PSD2)", AccountTypes: []models.AccountType{models.AccountTypeBank},
				Config: models.SyncProviderConfig{},
			},
		},
	)
}

// NormalizeConfig validates and normalizes the public configuration of a provider
func NormalizeConfig(providerID string, cfg models.SyncConfig) (models.SyncConfig, error) {
	switch providerID {
	case connector.ProviderBitcoin:
		addresses, err := bitcoin.ValidateAddresses(cfg.Addresses)
		if err != nil {
			return models.SyncConfig{}, models.ErrSyncAddressInvalid
		}
		return models.SyncConfig{Addresses: addresses}, nil
	case connector.ProviderEthereum:
		addresses, err := ethereum.ValidateAddresses(cfg.Addresses)
		if err != nil {
			return models.SyncConfig{}, models.ErrSyncAddressInvalid
		}
		chains, ok := ethereum.ValidateChains(cfg.Chains)
		if !ok {
			return models.SyncConfig{}, models.ErrSyncChainInvalid
		}
		return models.SyncConfig{Addresses: addresses, Chains: chains}, nil
	}
	// credentials based providers: no public configuration
	return models.SyncConfig{}, nil
}

package service

import (
	"context"
	"sort"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/compute"
	"github.com/Zapharaos/fihub-backend/cmd/portfolio/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/Zapharaos/fihub-backend/internal/portfolio"
	"github.com/google/uuid"
)

const (
	// taxCurrency is the currency of the French tax forms
	taxCurrency = "EUR"
	// firstTaxYear is the first year accepted by the tax report
	firstTaxYear = 2000
	// maxWarnings is the maximum number of data quality warnings returned
	maxWarnings = 20
)

// securitiesAccount indicates whether an account is an ordinary securities account (form 2074)
func securitiesAccount(t models.AccountType) bool {
	return t == models.AccountTypeCTO || t == models.AccountTypeBrokerage
}

// GetTaxReport implements the GetTaxReport RPC method: forms 2086 (crypto-assets, global portfolio method) and
// 2074 (securities of the ordinary accounts) for a year, and the information of the tax wrappers. The history is
// replayed in EUR (rates of the day of each operation). This is an aid, not tax advice.
func (s *Service) GetTaxReport(ctx context.Context, req *portfoliopb.GetTaxReportRequest) (*portfoliopb.GetTaxReportResponse, error) {
	response := &portfoliopb.GetTaxReportResponse{Currency: taxCurrency, Wrappers: []*portfoliopb.Wrapper{}, Warnings: []string{},
		Crypto:     &portfoliopb.CryptoTax{Disposals: []*portfoliopb.CryptoDisposal{}},
		Securities: &portfoliopb.SecuritiesTax{Disposals: []*portfoliopb.SecuritiesDisposal{}}}
	userID, err := parseUser(req.GetUserId())
	if err != nil {
		return response, err
	}
	now := s.now()
	year := int(req.GetYear())
	if year == 0 {
		year = now.Year() - 1
	}
	if year < firstTaxYear || year > now.Year() {
		return response, invalid(ErrYearInvalid)
	}
	response.Year = int32(year)
	end := time.Date(year, 12, 31, 0, 0, 0, 0, time.UTC)
	if today := portfolio.Day(now); end.After(today) {
		end = today
	}

	result, inputs, err := compute.Run(ctx, repositories.R(), s.fx(), userID, taxCurrency, end, end)
	if err != nil {
		return response, internal(err, "Failed to compute the tax report")
	}
	assets := map[uuid.UUID]portfolio.Asset{}
	for _, a := range inputs.Assets {
		assets[a.ID] = a
	}
	accounts := map[uuid.UUID]portfolio.Account{}
	for _, a := range inputs.Accounts {
		accounts[a.ID] = a
	}
	isCrypto := func(id uuid.UUID) bool { return assets[id].Type == models.AssetCrypto }

	crypto := portfolio.Crypto2086Report(year, result.Disposals, result.Acquisitions, isCrypto)
	response.Crypto = &portfoliopb.CryptoTax{TotalProceeds: amount(crypto.TotalProceeds), TotalFees: amount(crypto.TotalFees),
		TotalGain: amount(crypto.TotalGain), CryptoExchanges: int32(crypto.CryptoExchanges), Exempt: crypto.Exempt,
		Threshold: amount(portfolio.CryptoExemptionThreshold), Disposals: []*portfoliopb.CryptoDisposal{}}
	for _, d := range crypto.Disposals {
		response.Crypto.Disposals = append(response.Crypto.Disposals, &portfoliopb.CryptoDisposal{
			Date: dayString(d.Date), AccountId: d.AccountID.String(), AccountName: accounts[d.AccountID].Name,
			AssetId: d.AssetID.String(), Symbol: assets[d.AssetID].Symbol, Quantity: d.Quantity.String(),
			Proceeds: amount(d.Proceeds), Fees: amount(d.Fees), PortfolioValue: amount(d.PortfolioValue),
			ValueAdjusted: d.ValueAdjusted, AcquisitionTotal: amount(d.AcquisitionTotal),
			ImputedBefore: amount(d.ImputedBefore), NetAcquisition: amount(d.NetAcquisition),
			Fraction: amount(d.Fraction), Gain: amount(d.Gain)})
	}

	securities := portfolio.Securities2074Report(year, result.Disposals, result.Incomes, func(accountID, assetID uuid.UUID) bool {
		return securitiesAccount(accounts[accountID].Type) && !isCrypto(assetID)
	})
	response.Securities = &portfoliopb.SecuritiesTax{Proceeds: amount(securities.Proceeds), Gains: amount(securities.Gains),
		Losses: amount(securities.Losses), Net: amount(securities.Net), Dividends: amount(securities.Dividends),
		Interest: amount(securities.Interest), Disposals: []*portfoliopb.SecuritiesDisposal{}}
	for _, d := range securities.Disposals {
		a := assets[d.AssetID]
		response.Securities.Disposals = append(response.Securities.Disposals, &portfoliopb.SecuritiesDisposal{
			Date: dayString(d.Date), AccountId: d.AccountID.String(), AccountName: accounts[d.AccountID].Name,
			AssetId: d.AssetID.String(), Symbol: a.Symbol, Name: a.Name, Quantity: d.Quantity.String(),
			Proceeds: amount(d.Proceeds), Fees: amount(d.Fees), AverageCost: amount(d.AverageCost),
			CostBasis: amount(d.CostBasis), Gain: amount(d.Realized)})
	}

	for _, w := range portfolio.WrapperReport(inputs.Accounts, result.Flows, now) {
		out := &portfoliopb.Wrapper{AccountId: w.AccountID.String(), Name: w.Name, Type: string(w.Type),
			MilestoneYears: int32(w.MilestoneYears), MilestoneReached: w.MilestoneReached,
			Deposits: amount(w.Deposits), Withdrawals: amount(w.Withdrawals)}
		if w.OpenedAt != nil {
			v := dayString(*w.OpenedAt)
			out.OpenedAt = &v
		}
		if w.MilestoneDate != nil {
			v := dayString(*w.MilestoneDate)
			out.MilestoneDate = &v
		}
		if w.Ceiling != nil {
			v := amount(*w.Ceiling)
			out.Ceiling = &v
		}
		if w.Remaining != nil {
			v := amount(*w.Remaining)
			out.Remaining = &v
		}
		response.Wrappers = append(response.Wrappers, out)
	}

	seen := map[string]bool{}
	for _, w := range result.Warnings {
		text := w.Code
		if w.Detail != "" {
			text += ": " + w.Detail
		}
		if a, ok := assets[w.AssetID]; ok && w.Code != portfolio.WarnRateMissing {
			text += " (" + a.Symbol + ")"
		}
		if !seen[text] && len(response.Warnings) < maxWarnings {
			seen[text] = true
			response.Warnings = append(response.Warnings, text)
		}
	}
	sort.Strings(response.Warnings)
	return response, nil
}

package service

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/fx"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"github.com/shopspring/decimal"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// cashFlowTopCounterparties is the number of counterparties returned
const cashFlowTopCounterparties = 5

// GetCashFlow implements the GetCashFlow RPC method: monthly income, expenses and net of the bank accounts
func (s *Service) GetCashFlow(ctx context.Context, req *transactionpb.GetCashFlowRequest) (*transactionpb.GetCashFlowResponse, error) {
	filter, currency, err := parseCashFlowRequest(req, time.Now())
	if err != nil {
		zap.L().Warn("Invalid cash flow request", zap.Error(err))
		return &transactionpb.GetCashFlowResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}
	rows, accounts, err := repositories.R().CashFlowRows(filter)
	if err != nil {
		zap.L().Error("Cannot get the cash flow", zap.String("uuid", filter.UserID.String()), zap.Error(err))
		return &transactionpb.GetCashFlowResponse{}, status.Error(codes.Internal, "Failed to get the cash flow")
	}

	available := availableStatsCurrencies(rows)
	var conversion statsConversion
	if currency != "" {
		rows, conversion = ConvertStatsRows(ctx, rows, currency, fx.S())
	}
	flow := ComputeCashFlow(rows, filter, currency)
	flow.AvailableCurrencies = available
	flow.AccountCount = accounts
	flow.Converted = conversion.converted
	flow.MissingRateCount = conversion.missing
	return mappers.CashFlowToProto(flow), nil
}

// parseCashFlowRequest validates a request (default period: the last 12 months, current month included)
func parseCashFlowRequest(req *transactionpb.GetCashFlowRequest, now time.Time) (models.CashFlowFilter, string, error) {
	var filter models.CashFlowFilter
	var err error
	if filter.UserID, err = uuid.Parse(req.GetUserId()); err != nil {
		return filter, "", errors.New("invalid user ID")
	}
	if req.AccountId != nil && *req.AccountId != "" {
		if filter.AccountID, err = uuid.Parse(*req.AccountId); err != nil {
			return filter, "", models.ErrAccountInvalid
		}
	}
	currency := ""
	if req.GetCurrency() != "" {
		currency = models.NormalizeCurrency(req.GetCurrency())
		if !models.IsValidCurrency(currency) {
			return filter, "", errors.New("currency-invalid")
		}
	}
	filter.To = now.UTC()
	if req.GetTo() != nil {
		filter.To = req.GetTo().AsTime().UTC()
	}
	filter.From = monthStart(filter.To).AddDate(0, -11, 0)
	if req.GetFrom() != nil {
		filter.From = req.GetFrom().AsTime().UTC()
	}
	if filter.From.After(filter.To) {
		return filter, "", errors.New("date-invalid")
	}
	return filter, currency, nil
}

type cashFlowAcc struct{ income, expenses, interest, fees decimal.Decimal }

func (a *cashFlowAcc) toModel(month string) models.CashFlowMonth {
	return models.CashFlowMonth{Month: month, Income: money(a.income), Expenses: money(a.expenses),
		Net: money(a.income.Sub(a.expenses)), Interest: money(a.interest), Fees: money(a.fees)}
}

type cashFlowParty struct {
	name             string
	income, expenses decimal.Decimal
	count            int64
}

// ComputeCashFlow aggregates the bank transactions per month (continuous series over the filter period).
//
// Conventions:
//   - only the rows in the currency are used (rows already converted when a currency was requested; an empty
//     currency selects the most used one)
//   - income: DEPOSIT, INTEREST, DIVIDEND; expenses: WITHDRAWAL, FEE (its price, else its fee field)
//   - a fee field on another row is an expense too
//   - TRANSFER_IN / TRANSFER_OUT (internal transfers between the accounts of the user) are left out
func ComputeCashFlow(rows []models.TransactionStatsRow, filter models.CashFlowFilter, currency string) models.CashFlow {
	currency, _ = selectStatsCurrency(rows, currency)
	result := models.CashFlow{Currency: currency, From: filter.From, To: filter.To,
		Months: []models.CashFlowMonth{}, TopCounterparties: []models.CashFlowCounterparty{}}

	months := map[string]*cashFlowAcc{}
	total := &cashFlowAcc{}
	parties := map[string]*cashFlowParty{}
	for _, row := range rows {
		if row.Currency != currency {
			continue
		}
		if row.Type == models.TransferIn || row.Type == models.TransferOut {
			result.TransferCount++
			continue
		}
		var income, expense, interest, fee decimal.Decimal
		amount := row.Price.Abs()
		switch row.Type {
		case models.DEPOSIT, models.DIVIDEND:
			income = amount
		case models.INTEREST:
			income, interest = amount, amount
		case models.WITHDRAWAL:
			expense = amount
		case models.FEE:
			if amount.IsZero() {
				amount = row.Fee.Abs()
			}
			expense, fee = amount, amount
		default:
			continue
		}
		if row.Type != models.FEE && row.Fee.IsPositive() && (row.FeeCurrency == "" || row.FeeCurrency == currency) {
			expense, fee = expense.Add(row.Fee), fee.Add(row.Fee)
		}

		key := row.Date.UTC().Format(monthLayout)
		m := months[key]
		if m == nil {
			m = &cashFlowAcc{}
			months[key] = m
		}
		for _, acc := range []*cashFlowAcc{m, total} {
			acc.income, acc.expenses = acc.income.Add(income), acc.expenses.Add(expense)
			acc.interest, acc.fees = acc.interest.Add(interest), acc.fees.Add(fee)
		}
		if name := strings.TrimSpace(row.Counterparty); name != "" {
			k := strings.ToLower(name)
			p := parties[k]
			if p == nil {
				p = &cashFlowParty{name: name}
				parties[k] = p
			}
			p.income, p.expenses, p.count = p.income.Add(income), p.expenses.Add(expense), p.count+1
		}
	}

	for m := monthStart(filter.From); !m.After(filter.To); m = m.AddDate(0, 1, 0) {
		key := m.Format(monthLayout)
		acc := months[key]
		if acc == nil {
			acc = &cashFlowAcc{}
		}
		result.Months = append(result.Months, acc.toModel(key))
	}
	result.Totals = total.toModel("")

	list := make([]*cashFlowParty, 0, len(parties))
	for _, p := range parties {
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool {
		vi, vj := list[i].income.Add(list[i].expenses), list[j].income.Add(list[j].expenses)
		if !vi.Equal(vj) {
			return vi.GreaterThan(vj)
		}
		return list[i].name < list[j].name
	})
	for i, p := range list {
		if i == cashFlowTopCounterparties {
			break
		}
		result.TopCounterparties = append(result.TopCounterparties, models.CashFlowCounterparty{
			Name: p.name, Income: money(p.income), Expenses: money(p.expenses), Count: p.count})
	}
	return result
}

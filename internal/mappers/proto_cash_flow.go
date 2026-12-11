package mappers

import (
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func cashFlowMonthToProto(m models.CashFlowMonth) *transactionpb.CashFlowMonth {
	return &transactionpb.CashFlowMonth{Month: m.Month, Income: m.Income, Expenses: m.Expenses, Net: m.Net,
		Interest: m.Interest, Fees: m.Fees}
}

// CashFlowToProto converts a models.CashFlow to a GetCashFlowResponse
func CashFlowToProto(c models.CashFlow) *transactionpb.GetCashFlowResponse {
	response := &transactionpb.GetCashFlowResponse{
		Currency: c.Currency, AvailableCurrencies: c.AvailableCurrencies,
		From: timestamppb.New(c.From), To: timestamppb.New(c.To),
		Months: make([]*transactionpb.CashFlowMonth, 0, len(c.Months)), Totals: cashFlowMonthToProto(c.Totals),
		TopCounterparties: make([]*transactionpb.CashFlowCounterparty, 0, len(c.TopCounterparties)),
		AccountCount:      c.AccountCount, Converted: c.Converted, MissingRateCount: c.MissingRateCount,
		TransferCount: c.TransferCount,
	}
	for _, m := range c.Months {
		response.Months = append(response.Months, cashFlowMonthToProto(m))
	}
	for _, p := range c.TopCounterparties {
		response.TopCounterparties = append(response.TopCounterparties, &transactionpb.CashFlowCounterparty{
			Name: p.Name, Income: p.Income, Expenses: p.Expenses, Count: p.Count})
	}
	return response
}

// CashFlowFromProto converts a GetCashFlowResponse to a models.CashFlow (API side)
func CashFlowFromProto(r *transactionpb.GetCashFlowResponse) models.CashFlow {
	toModel := func(m *transactionpb.CashFlowMonth) models.CashFlowMonth {
		if m == nil {
			return models.CashFlowMonth{Income: "0", Expenses: "0", Net: "0", Interest: "0", Fees: "0"}
		}
		return models.CashFlowMonth{Month: m.GetMonth(), Income: m.GetIncome(), Expenses: m.GetExpenses(),
			Net: m.GetNet(), Interest: m.GetInterest(), Fees: m.GetFees()}
	}
	c := models.CashFlow{Currency: r.GetCurrency(), AvailableCurrencies: r.GetAvailableCurrencies(),
		From: r.GetFrom().AsTime(), To: r.GetTo().AsTime(), Totals: toModel(r.GetTotals()),
		Months: []models.CashFlowMonth{}, TopCounterparties: []models.CashFlowCounterparty{},
		AccountCount: r.GetAccountCount(), Converted: r.GetConverted(), MissingRateCount: r.GetMissingRateCount(),
		TransferCount: r.GetTransferCount()}
	if c.AvailableCurrencies == nil {
		c.AvailableCurrencies = []string{}
	}
	for _, m := range r.GetMonths() {
		c.Months = append(c.Months, toModel(m))
	}
	for _, p := range r.GetTopCounterparties() {
		c.TopCounterparties = append(c.TopCounterparties, models.CashFlowCounterparty{Name: p.GetName(),
			Income: p.GetIncome(), Expenses: p.GetExpenses(), Count: p.GetCount()})
	}
	return c
}

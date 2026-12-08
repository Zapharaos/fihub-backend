package handlers

import (
	"net/http"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/brokerpb"
	"github.com/Zapharaos/fihub-backend/gen/go/portfoliopb"
	"github.com/Zapharaos/fihub-backend/gen/go/syncpb"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/shopspring/decimal"
	"go.uber.org/zap"
)

// GetTransactionDetail godoc
//
// @Id 				GetTransactionDetail
//
// @Summary 		Get the detail of a transaction
// @Description 	Returns a transaction with its broker, account and asset (logo included), its origin (file import or
// @Description 	synchronization run) and its effect on the position (quantity, PRU and cost basis before / after,
// @Description 	realized P&L of a sale) computed from the daily portfolio snapshots (null when none yet).
// @Tags 			Transactions
// @Produce 		json
// @Param 			id path 		string true 				"transaction id"
// @Security 		Bearer
// @Success 		200 {object} 	models.TransactionDetail 	"transaction detail"
// @Failure 		400 {object} 	render.ErrorResponse 		"Bad Request"
// @Failure 		401 {string} 	string 						"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 		"Not Found"
// @Failure 		500 {object} 	render.ErrorResponse 		"Internal Server Error"
// @Router /api/v1/transaction/{id}/detail [get]
func GetTransactionDetail(w http.ResponseWriter, r *http.Request) {
	transactionID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	response, err := clients.C().Transaction().GetTransaction(r.Context(), &transactionpb.GetTransactionRequest{
		TransactionId: transactionID.String(),
	})
	if err != nil {
		zap.L().Warn("Get transaction", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	transaction := mappers.TransactionFromProto(response.GetTransaction())
	if transaction.UserID.String() != userID {
		// same answer as an unknown transaction: the existence of another user's transaction is not disclosed
		render.NotFound(w, r, nil)
		return
	}

	responseBroker, err := clients.C().Broker().GetBroker(r.Context(), &brokerpb.GetBrokerRequest{Id: transaction.BrokerID.String()})
	if err != nil {
		zap.L().Error("Get broker", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	transaction.Broker = mappers.BrokerFromProto(responseBroker.GetBroker())

	detail := models.TransactionDetail{
		Transaction: transaction,
		Origin: models.TransactionOrigin{Source: transaction.Source, ImportID: transaction.ImportID,
			ImportFilename: transaction.ImportFilename, SyncRunID: transaction.SyncRunID},
	}

	// the run and the effect are optional: a failure leaves them null
	if transaction.SyncRunID != nil {
		run, err := clients.C().Sync().GetSyncRun(r.Context(), &syncpb.GetSyncRunRequest{UserId: userID, RunId: transaction.SyncRunID.String()})
		if err != nil {
			zap.L().Warn("Get transaction sync run", zap.Error(err))
		} else {
			syncRun := mappers.SyncRunFromProto(run.GetRun())
			detail.Origin.SyncRun = &syncRun
		}
	}
	position, err := clients.C().Portfolio().GetAssetPosition(r.Context(), &portfoliopb.GetAssetPositionRequest{
		UserId: userID, AssetId: transaction.AssetID.String(), AccountIds: []string{transaction.AccountID.String()},
	})
	if err != nil {
		zap.L().Warn("Get transaction effect", zap.Error(err))
	} else {
		detail.Effect = transactionEffect(transaction, position)
	}
	render.JSON(w, r, detail)
}

// transactionEffect computes the effect of a transaction from the PRU history of its position (one point per day
// with a change). nil when the history has no point on or after the day of the transaction.
func transactionEffect(t models.Transaction, position *portfoliopb.GetAssetPositionResponse) *models.TransactionEffect {
	day := t.Date.UTC().Format("2006-01-02")
	var before, after *portfoliopb.CostPoint
	for _, p := range position.GetHistory() {
		switch {
		case p.GetDate() < day:
			before = p
		case p.GetDate() == day:
			after = p
		}
	}
	if after == nil {
		if before == nil {
			return nil
		}
		// no change recorded on the day (dividend, fee...): the position is unchanged
		after = before
	}
	zero := &portfoliopb.CostPoint{Quantity: "0", AverageCost: "0", CostBasis: "0"}
	if before == nil {
		before = zero
	}
	currency := position.GetPosition().GetCurrency()
	effect := &models.TransactionEffect{
		Currency:       currency,
		QuantityBefore: before.GetQuantity(), QuantityAfter: after.GetQuantity(),
		AverageCostBefore: before.GetAverageCost(), AverageCostAfter: after.GetAverageCost(),
		// the cost basis of the history is in the base currency: the native one is quantity × PRU
		CostBasisBefore: nativeCost(before), CostBasisAfter: nativeCost(after),
	}
	if t.Type == models.SELL && (currency == "" || currency == t.Currency) {
		pru, err := decimal.NewFromString(before.GetAverageCost())
		if err == nil {
			realized := t.Quantity.Mul(t.PriceUnit.Sub(pru)).Sub(t.Fee).Round(8).String()
			effect.RealizedPnl = &realized
		}
	}
	return effect
}

// nativeCost returns quantity × PRU of a history point (cost currency)
func nativeCost(p *portfoliopb.CostPoint) string {
	quantity, err1 := decimal.NewFromString(p.GetQuantity())
	pru, err2 := decimal.NewFromString(p.GetAverageCost())
	if err1 != nil || err2 != nil {
		return "0"
	}
	return quantity.Mul(pru).Round(8).String()
}

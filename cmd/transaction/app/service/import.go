package service

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Zapharaos/fihub-backend/cmd/transaction/app/repositories"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/importer"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"github.com/google/uuid"
	"go.uber.org/zap"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// sanitizeFilename keeps the base name of an uploaded file (max 255 characters)
func sanitizeFilename(name string) string {
	name = filepath.Base(strings.ReplaceAll(strings.TrimSpace(name), `\`, "/"))
	if name == "." || name == "/" || name == "" {
		name = "import"
	}
	runes := []rune(name)
	if len(runes) > 255 {
		name = string(runes[:255])
	}
	return name
}

// selectPreset returns the preset to use and the detected preset id (nil when none matches)
func selectPreset(presetID string, table importer.Table, mappingJSON []byte) (*importer.Preset, *string, *models.ImportMapping, error) {
	var detectedID *string
	detected, ok := importer.DetectPreset(table.Headers)
	if ok {
		id := detected.Info.ID
		detectedID = &id
	}

	var preset *importer.Preset
	switch presetID {
	case "", importer.PresetAuto:
		if detected == nil {
			// the headers of the import template (or of an export) are mapped automatically
			if importer.TemplateMapping(table.Headers) != nil {
				preset, _ = importer.GetPreset(importer.PresetGeneric)
				break
			}
			return nil, detectedID, nil, models.ErrImportPresetUndetected
		}
		preset = detected
	default:
		p, found := importer.GetPreset(presetID)
		if !found {
			return nil, detectedID, nil, models.ErrImportPresetInvalid
		}
		preset = p
	}
	if !slices.Contains(preset.Info.Formats, table.Format) {
		return nil, detectedID, nil, models.ErrFormatInvalid
	}

	var mapping *models.ImportMapping
	if preset.Info.ID == importer.PresetGeneric {
		if len(strings.TrimSpace(string(mappingJSON))) == 0 {
			if mapping := importer.TemplateMapping(table.Headers); mapping != nil {
				return preset, detectedID, mapping, nil
			}
			// no mapping yet: the preview only exposes the columns (rows in error mapping-required)
			return preset, detectedID, nil, nil
		}
		mapping = &models.ImportMapping{}
		if json.Unmarshal(mappingJSON, mapping) != nil {
			return nil, detectedID, nil, models.ErrImportMappingInvalid
		}
		if err := importer.ValidateMapping(mapping, table.Headers); err != nil {
			return nil, detectedID, nil, err
		}
	}
	return preset, detectedID, mapping, nil
}

// assetTypeOfPreset returns the type of the assets created by an import
func assetTypeOfPreset(presetID string) models.AssetType {
	if p, ok := importer.GetPreset(presetID); ok {
		return p.AssetType
	}
	return models.AssetOther
}

// PreviewImport implements the PreviewImport RPC method: the file is parsed, converted with the preset and
// compared with the account transactions. The preview is stored for models.ImportPreviewTTL, bound to the user.
func (s *Service) PreviewImport(ctx context.Context, req *transactionpb.PreviewImportRequest) (*transactionpb.PreviewImportResponse, error) {
	userID, accountID, err := parseIDs(req.GetUserId(), req.GetAccountId(), "account")
	if err != nil {
		return &transactionpb.PreviewImportResponse{}, err
	}
	account, err := getOwnedAccount(userID, accountID)
	if err != nil {
		return &transactionpb.PreviewImportResponse{}, err
	}

	filename := sanitizeFilename(req.GetFilename())
	table, err := importer.ReadTable(filename, req.GetFile())
	if err != nil {
		return &transactionpb.PreviewImportResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}
	preset, detectedID, mapping, err := selectPreset(req.GetPreset(), table, req.GetMappingJson())
	if err != nil {
		return &transactionpb.PreviewImportResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}

	var converted []importer.Row
	if preset.Info.ID == importer.PresetGeneric && mapping == nil {
		converted = make([]importer.Row, len(table.Rows))
		for i := range table.Rows {
			converted[i] = importer.Row{Line: table.Lines[i], Errors: []string{models.ErrImportMappingRequired.Error()}}
		}
	} else {
		converted = importer.Convert(table, preset, importer.Options{Mapping: mapping, DefaultCurrency: account.Currency})
	}
	preview, err := buildPreview(account, converted)
	if err != nil {
		zap.L().Error("Build import preview", zap.String("account_id", accountID.String()), zap.Error(err))
		return &transactionpb.PreviewImportResponse{}, status.Error(codes.Internal, "Failed to preview import")
	}
	preview.ID = uuid.New()
	preview.Preset = preset.Info.ID
	preview.Filename = filename
	preview.Format = table.Format
	preview.DetectedPreset = detectedID
	preview.Columns = table.Headers
	preview.ExpiresAt = time.Now().UTC().Add(models.ImportPreviewTTL).Truncate(time.Second)

	if err := repositories.Imports().SavePreview(userID, preview); err != nil {
		zap.L().Error("Save import preview", zap.String("account_id", accountID.String()), zap.Error(err))
		return &transactionpb.PreviewImportResponse{}, writeErrorStatus(err, "Failed to preview import")
	}

	payload, err := json.Marshal(preview)
	if err != nil {
		return &transactionpb.PreviewImportResponse{}, status.Error(codes.Internal, "Failed to preview import")
	}
	return &transactionpb.PreviewImportResponse{PreviewJson: payload}, nil
}

// buildPreview computes the status of every converted row (new / duplicate / error), resolves the assets
// and the summary
func buildPreview(account models.Account, converted []importer.Row) (models.ImportPreview, error) {
	externalIDs := make([]string, 0, len(converted))
	for _, row := range converted {
		externalIDs = append(externalIDs, row.ExternalID)
	}
	existing, err := repositories.Imports().ExistingExternalIDs(account.ID, externalIDs)
	if err != nil {
		return models.ImportPreview{}, err
	}

	type assetKey struct{ symbol, isin string }
	type resolved struct {
		id    uuid.UUID
		found bool
	}
	assets := map[assetKey]resolved{}
	toCreate := map[assetKey]bool{}
	seen := map[string]bool{}

	preview := models.ImportPreview{AccountID: account.ID, Rows: make([]models.ImportRow, len(converted))}
	for i, c := range converted {
		row := models.ImportRow{Line: c.Line, Errors: c.Errors, ExternalID: c.ExternalID}
		n := c.Transaction
		if n != nil {
			t := &models.ImportTransaction{
				AccountID:   account.ID,
				Date:        n.Date,
				Type:        n.Type,
				Quantity:    n.Quantity,
				Price:       n.Price,
				PriceUnit:   n.PriceUnit.Decimal,
				Currency:    n.Currency,
				Fee:         n.Fee,
				FeeCurrency: n.FeeCurrency,
				Notes:       n.Notes,
				AssetSymbol: n.AssetSymbol,
				AssetISIN:   n.AssetISIN,
				AssetName:   n.AssetName,
			}
			row.Transaction = t
		}

		switch {
		case len(row.Errors) > 0 || row.Transaction == nil:
			row.Status = models.ImportRowError
		case existing[row.ExternalID]:
			row.Status = models.ImportRowDuplicate
		case seen[row.ExternalID]:
			row.Status = models.ImportRowDuplicate
			row.Errors = append(row.Errors, importer.ErrCodeDuplicateInFile)
		default:
			row.Status = models.ImportRowNew
		}
		if row.ExternalID != "" {
			seen[row.ExternalID] = true
		}

		if row.Status != models.ImportRowError {
			t := row.Transaction
			key := assetKey{symbol: t.AssetSymbol}
			if t.AssetISIN != nil {
				key.isin = *t.AssetISIN
			}
			r, known := assets[key]
			if !known {
				id, found, err := repositories.Imports().ResolveAsset(t.AssetSymbol, t.AssetISIN)
				if err != nil {
					return models.ImportPreview{}, err
				}
				r = resolved{id: id, found: found}
				assets[key] = r
			}
			if r.found {
				id := r.id
				t.AssetID = &id
			} else if row.Status == models.ImportRowNew {
				toCreate[key] = true
			}
		}

		switch row.Status {
		case models.ImportRowNew:
			preview.Summary.New++
		case models.ImportRowDuplicate:
			preview.Summary.Duplicate++
		default:
			preview.Summary.Error++
		}
		preview.Rows[i] = row
	}
	preview.Summary.Total = len(converted)
	preview.Summary.AssetsToCreate = len(toCreate)
	return preview, nil
}

// CommitImport implements the CommitImport RPC method.
func (s *Service) CommitImport(ctx context.Context, req *transactionpb.CommitImportRequest) (*transactionpb.CommitImportResponse, error) {
	userID, importID, err := parseIDs(req.GetUserId(), req.GetImportId(), "import")
	if err != nil {
		return &transactionpb.CommitImportResponse{}, err
	}
	skip := make(map[int]bool, len(req.GetSkipLines()))
	for _, line := range req.GetSkipLines() {
		skip[int(line)] = true
	}

	result, err := repositories.Imports().Commit(userID, importID, skip, assetTypeOfPreset)
	if err != nil {
		if !errors.Is(err, models.ErrImportNotFound) && !errors.Is(err, models.ErrImportAlreadyCommitted) {
			zap.L().Error("Commit import", zap.String("import_id", importID.String()), zap.Error(err))
		}
		return &transactionpb.CommitImportResponse{}, writeErrorStatus(err, "Failed to commit import")
	}
	return mappers.ImportResultToProto(result), nil
}

// ListImports implements the ListImports RPC method.
func (s *Service) ListImports(ctx context.Context, req *transactionpb.ListImportsRequest) (*transactionpb.ListImportsResponse, error) {
	userID, err := uuid.Parse(req.GetUserId())
	if err != nil {
		return &transactionpb.ListImportsResponse{}, status.Error(codes.InvalidArgument, "Invalid user ID")
	}
	page, pageSize, err := models.NormalizePagination(int(req.GetPage()), int(req.GetPageSize()),
		models.DefaultImportPageSize, models.MaxPageSize)
	if err != nil {
		return &transactionpb.ListImportsResponse{}, status.Error(codes.InvalidArgument, err.Error())
	}
	records, total, err := repositories.Imports().List(userID, page, pageSize)
	if err != nil {
		zap.L().Error("List imports", zap.Error(err))
		return &transactionpb.ListImportsResponse{}, status.Error(codes.Internal, "Failed to list imports")
	}
	result := make([]*transactionpb.ImportRecord, len(records))
	for i, r := range records {
		result[i] = mappers.ImportRecordToProto(r)
	}
	return &transactionpb.ListImportsResponse{
		Imports:  result,
		Total:    total,
		Page:     int32(page),
		PageSize: int32(pageSize),
	}, nil
}

// DeleteImport implements the DeleteImport RPC method: the transactions created by the import are deleted.
func (s *Service) DeleteImport(ctx context.Context, req *transactionpb.DeleteImportRequest) (*transactionpb.DeleteImportResponse, error) {
	userID, importID, err := parseIDs(req.GetUserId(), req.GetImportId(), "import")
	if err != nil {
		return &transactionpb.DeleteImportResponse{}, err
	}
	deleted, err := repositories.Imports().Delete(userID, importID)
	if err != nil {
		if !errors.Is(err, models.ErrImportNotFound) {
			zap.L().Error("Delete import", zap.String("import_id", importID.String()), zap.Error(err))
		}
		return &transactionpb.DeleteImportResponse{}, writeErrorStatus(err, "Failed to delete import")
	}
	return &transactionpb.DeleteImportResponse{Deleted: int32(min(deleted, int64(models.ImportMaxRows)))}, nil
}

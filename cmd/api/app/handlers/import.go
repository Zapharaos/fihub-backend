package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/Zapharaos/fihub-backend/cmd/api/app/clients"
	"github.com/Zapharaos/fihub-backend/cmd/api/app/handlers/render"
	"github.com/Zapharaos/fihub-backend/gen/go/transactionpb"
	"github.com/Zapharaos/fihub-backend/internal/importer"
	"github.com/Zapharaos/fihub-backend/internal/mappers"
	"github.com/Zapharaos/fihub-backend/internal/models"
	"go.uber.org/zap"
)

// importMultipartOverhead is the allowance for the multipart envelope and the other form fields
const importMultipartOverhead = 1 << 20

// importMultipartMemory is the part of the multipart form kept in memory (the rest goes to temporary files)
const importMultipartMemory = 12 << 20

// renderTooLarge returns an HTTP status 413 with the file-too-large code
func renderTooLarge(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusRequestEntityTooLarge)
	render.JSON(w, r, render.ErrorResponse{Title: "Request Entity Too Large", Message: models.ErrImportFileTooLarge.Error()})
}

// ListImportPresets godoc
//
// @Id 			ListImportPresets
//
// @Summary 	List import presets
// @Description Lists the supported file formats. Presets with validated=false were written from public documentation
// @Description and not checked against a real export.
// @Tags 		Imports
// @Produce 	json
// @Security 	Bearer
// @Success 	200 {array} 	models.ImportPresetInfo "presets"
// @Failure 	401 {string} 	string 					"Permission denied"
// @Router /api/v1/import/presets [get]
func ListImportPresets(w http.ResponseWriter, r *http.Request) {
	if _, ok := U().GetUserIDFromContext(r); !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	render.JSON(w, r, importer.Presets())
}

// PreviewImport godoc
//
// @Id 				PreviewImport
//
// @Summary 		Preview a file import
// @Description 	Parses a CSV (separator , ; or tab, UTF-8 with or without BOM, Windows-1252) or XLSX (first sheet) file
// @Description 	of at most 10 MiB and 50 000 rows, converts it with a preset and flags the new, duplicate and invalid rows.
// @Description 	The preview is valid 30 minutes and can only be committed by its author.
// @Tags 			Imports
// @Accept 			multipart/form-data
// @Produce 		json
// @Param 			file 		formData 	file 	true 	"CSV or XLSX file"
// @Param 			account_id 	formData 	string 	true 	"account id"
// @Param 			preset 		formData 	string 	false 	"preset id or auto (default)"
// @Param 			mapping 	formData 	string 	false 	"models.ImportMapping as JSON (generic preset)"
// @Security 		Bearer
// @Success 		200 {object} 	models.ImportPreview 	"preview"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request (file-invalid, file-too-many-rows, format-invalid, preset-invalid, preset-not-detected, mapping-invalid)"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 	"Not Found (account-not-found)"
// @Failure 		413 {object} 	render.ErrorResponse 	"Request Entity Too Large (file-too-large)"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/import/preview [post]
func PreviewImport(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, models.ImportMaxFileSize+importMultipartOverhead)
	if err := r.ParseMultipartForm(importMultipartMemory); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			renderTooLarge(w, r)
			return
		}
		render.BadRequest(w, r, models.ErrImportFileInvalid)
		return
	}
	defer func() {
		if err := r.MultipartForm.RemoveAll(); err != nil {
			zap.L().Warn("Remove multipart files", zap.Error(err))
		}
	}()

	file, header, err := r.FormFile("file")
	if err != nil {
		render.BadRequest(w, r, models.ErrImportFileInvalid)
		return
	}
	defer func() {
		if err := file.Close(); err != nil {
			zap.L().Warn("Close uploaded file", zap.Error(err))
		}
	}()
	data, err := io.ReadAll(io.LimitReader(file, models.ImportMaxFileSize+1))
	if err != nil {
		render.BadRequest(w, r, models.ErrImportFileInvalid)
		return
	}
	if len(data) > models.ImportMaxFileSize {
		renderTooLarge(w, r)
		return
	}

	response, err := clients.C().Transaction().PreviewImport(r.Context(), &transactionpb.PreviewImportRequest{
		UserId:      userID,
		AccountId:   r.FormValue("account_id"),
		Preset:      r.FormValue("preset"),
		Filename:    header.Filename,
		File:        data,
		MappingJson: []byte(r.FormValue("mapping")),
	})
	if err != nil {
		zap.L().Warn("Preview import", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write(response.GetPreviewJson()); err != nil {
		zap.L().Warn("Write import preview", zap.Error(err))
	}
}

// CommitImport godoc
//
// @Id 				CommitImport
//
// @Summary 		Commit a file import
// @Description 	Creates the missing assets and inserts the new rows of a preview in a single SQL transaction
// @Description 	(source csv). Lines listed in skip_lines are not imported.
// @Tags 			Imports
// @Accept 			json
// @Produce 		json
// @Param 			id 		path 	string 						true 	"import (preview) id"
// @Param 			body 	body 	models.ImportCommitInput 	false 	"lines to skip"
// @Security 		Bearer
// @Success 		200 {object} 	models.ImportResult 	"result"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 	"Not Found (import-not-found: unknown, expired or of another user)"
// @Failure 		409 {object} 	render.ErrorResponse 	"Conflict (import-already-committed)"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/import/{id}/commit [post]
func CommitImport(w http.ResponseWriter, r *http.Request) {
	importID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var input models.ImportCommitInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil && !errors.Is(err, io.EOF) {
		render.BadRequest(w, r, errBodyInvalid)
		return
	}
	skip := make([]int32, 0, len(input.SkipLines))
	for _, line := range input.SkipLines {
		if line < 1 || line > models.ImportMaxRows+1 {
			render.BadRequest(w, r, errors.New("skip-lines-invalid"))
			return
		}
		skip = append(skip, int32(line))
	}

	response, err := clients.C().Transaction().CommitImport(r.Context(), &transactionpb.CommitImportRequest{
		UserId:    userID,
		ImportId:  importID.String(),
		SkipLines: skip,
	})
	if err != nil {
		zap.L().Warn("Commit import", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	render.JSON(w, r, mappers.ImportResultFromProto(response))
}

// ListImports godoc
//
// @Id 				ListImports
//
// @Summary 		List imports
// @Description 	Gets a page of the committed imports of the authenticated user, most recent first.
// @Tags 			Imports
// @Produce 		json
// @Param 			page 		query 	int 	false 	"page (default 1)"
// @Param 			page_size 	query 	int 	false 	"page size (default 25, max 200)"
// @Security 		Bearer
// @Success 		200 {object} 	models.ImportRecordPage "Page of imports"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request (page-invalid)"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/import [get]
func ListImports(w http.ResponseWriter, r *http.Request) {
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	page, err := parseQueryInt(r.URL.Query().Get("page"))
	if err != nil || page < 0 {
		render.BadRequest(w, r, models.ErrPageInvalid)
		return
	}
	pageSize, err := parseQueryInt(r.URL.Query().Get("page_size"))
	if err != nil || pageSize < 0 || pageSize > models.MaxPageSize {
		render.BadRequest(w, r, models.ErrPageInvalid)
		return
	}

	response, err := clients.C().Transaction().ListImports(r.Context(), &transactionpb.ListImportsRequest{
		UserId:   userID,
		Page:     int32(page),
		PageSize: int32(pageSize),
	})
	if err != nil {
		zap.L().Error("List imports", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	records := make([]models.ImportRecord, len(response.GetImports()))
	for i, record := range response.GetImports() {
		records[i] = mappers.ImportRecordFromProto(record)
	}
	render.JSON(w, r, models.NewPage(records, response.GetTotal(), int(response.GetPage()), int(response.GetPageSize())))
}

// DeleteImport godoc
//
// @Id 				DeleteImport
//
// @Summary 		Cancel an import
// @Description 	Deletes the transactions created by an import and the import record (assets created by the import are kept).
// @Tags 			Imports
// @Param 			id path 		string true 			"import id"
// @Security 		Bearer
// @Success 		200 {string} 	string 					"Status OK"
// @Failure 		400 {object} 	render.ErrorResponse 	"Bad Request"
// @Failure 		401 {string} 	string 					"Permission denied"
// @Failure 		404 {object} 	render.ErrorResponse 	"Not Found (import-not-found)"
// @Failure 		500 {object} 	render.ErrorResponse 	"Internal Server Error"
// @Router /api/v1/import/{id} [delete]
func DeleteImport(w http.ResponseWriter, r *http.Request) {
	importID, ok := U().ParseParamUUID(w, r, "id")
	if !ok {
		return
	}
	userID, ok := U().GetUserIDFromContext(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	response, err := clients.C().Transaction().DeleteImport(r.Context(), &transactionpb.DeleteImportRequest{
		UserId:   userID,
		ImportId: importID.String(),
	})
	if err != nil {
		zap.L().Warn("Delete import", zap.Error(err))
		render.ErrorCodesCodeToHttpCode(w, r, err)
		return
	}
	w.Header().Set("X-Deleted-Transactions", strconv.Itoa(int(response.GetDeleted())))
	render.OK(w, r)
}

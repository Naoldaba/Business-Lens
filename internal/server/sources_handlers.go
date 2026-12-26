package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/business-lens/business-lens/internal/connectors"
	"github.com/business-lens/business-lens/internal/fileimport"
	"github.com/business-lens/business-lens/internal/governance"
	"github.com/business-lens/business-lens/internal/logging"
	"github.com/business-lens/business-lens/internal/store"
)

// maxUploadBytes bounds a single file import.
const maxUploadBytes = 32 << 20 // 32 MiB

// profileRowSample is how many rows are sampled per table when profiling a
// Postgres source. Profiling is sample-based and labeled as such (spec §10).
const profileRowSample = 500

// pgCredentials is the secret payload we envelope-encrypt for a Postgres source.
// Only the password is secret; host/port/db/user/sslmode are stored in clear for
// display and DSN reconstruction.
type pgCredentials struct {
	Password string `json:"password"`
}

// --- List / detail -------------------------------------------------------

func (s *Server) handleListSources(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	sources, err := s.store.ListDataSources(r.Context(), caller.Session.OrganizationID, caller.User.ID)
	if err != nil {
		s.internalError(w, r, "list sources", err)
		return
	}
	if sources == nil {
		sources = []store.DataSource{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sources": sources})
}

func (s *Server) handleGetSource(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	detail, err := s.store.DataSourceByID(r.Context(), caller.Session.OrganizationID, caller.User.ID, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no data source with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "get source", err)
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

func (s *Server) handleDatasetSample(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	cols, rows, err := s.store.DatasetSample(r.Context(), caller.Session.OrganizationID,
		caller.User.ID, r.PathValue("id"), 50)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no dataset with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "dataset sample", err)
		return
	}
	if cols == nil {
		cols = []string{}
	}
	if rows == nil {
		rows = []map[string]any{}
	}
	// Database sources are queried live (not ingested into dataset_rows), so a
	// stored sample is empty for them — fetch a bounded read-only sample from the
	// live source instead. File imports keep their stored rows.
	if len(rows) == 0 {
		if liveCols, liveRows, ok := s.liveDatasetSample(r.Context(), caller.Session.OrganizationID,
			caller.User.ID, r.PathValue("id"), 50); ok {
			cols, rows = liveCols, liveRows
		}
	}
	// Phase 14: mask classified columns before the sample leaves the Go plane,
	// when org governance policy enables masking (spec §4). Column classification
	// is tenant-scoped, so this never leaks another tenant's data.
	rows = s.maskSampleRows(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), rows)
	writeJSON(w, http.StatusOK, map[string]any{"columns": cols, "rows": rows})
}

// liveDatasetSample fetches a bounded, read-only sample straight from a database
// source for a dataset that has no stored rows. It returns ok=false (rather than
// an error) on any problem, so the caller simply falls back to the empty sample.
func (s *Server) liveDatasetSample(ctx context.Context, orgID, userID, datasetID string, limit int) ([]string, []map[string]any, bool) {
	if s.cipher == nil {
		return nil, nil, false
	}
	sourceID, schema, table, kind, err := s.store.DatasetLocation(ctx, orgID, userID, datasetID)
	if err != nil || kind != "postgres" || table == "" {
		return nil, nil, false
	}
	detail, err := s.store.DataSourceByID(ctx, orgID, userID, sourceID)
	if err != nil {
		return nil, nil, false
	}
	password, err := s.decryptPGCredentials(ctx, orgID, userID, sourceID)
	if err != nil {
		return nil, nil, false
	}
	conn, err := connectors.NewPostgres(ctx, connectors.PostgresConfig{
		Host: detail.Source.Host, Port: detail.Source.Port, Database: detail.Source.Database,
		Username: detail.Source.DBUsername, Password: password, SSLMode: detail.Source.SSLMode,
	}, connectors.DefaultLimits)
	if err != nil {
		return nil, nil, false
	}
	defer conn.Close()

	tableRef := quoteIdent(table)
	if schema != "" {
		tableRef = quoteIdent(schema) + "." + tableRef
	}
	res, err := conn.RunQuery(ctx, "SELECT * FROM "+tableRef, nil, connectors.Limits{MaxRows: limit})
	if err != nil {
		return nil, nil, false
	}
	return res.Columns, sanitizeRows(res.Columns, res.Rows), true
}

// maskSampleRows applies each sensitive column's masking strategy to a bounded
// sample, honoring the org masking_enabled policy. On any lookup error it returns
// the rows unchanged rather than failing the request (masking is defense in depth
// over tenant-scoped data that the caller is already authorized to see).
func (s *Server) maskSampleRows(ctx context.Context, orgID, actorUserID, datasetID string, rows []map[string]any) []map[string]any {
	gov, err := s.store.GetGovernance(ctx, orgID, actorUserID)
	if err != nil || !gov.MaskingEnabled {
		return rows
	}
	maskBy, err := s.store.MaskingByDataset(ctx, orgID, actorUserID, datasetID)
	if err != nil || len(maskBy) == 0 {
		return rows
	}
	for _, row := range rows {
		for col, m := range maskBy {
			v, ok := row[col]
			if !ok || v == nil {
				continue
			}
			row[col] = governance.Mask(fmt.Sprint(v), governance.Masking(m))
		}
	}
	return rows
}

// --- Create a Postgres source -------------------------------------------

type createPostgresRequest struct {
	Name     string `json:"name"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Database string `json:"database"`
	Username string `json:"username"`
	Password string `json:"password"`
	SSLMode  string `json:"ssl_mode"`
}

func (s *Server) handleCreatePostgresSource(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	if s.cipher == nil {
		writeError(w, http.StatusServiceUnavailable, "encryption_unavailable",
			"credential encryption is not configured; set DATA_ENCRYPTION_KEY")
		return
	}

	var req createPostgresRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	req.Name = strings.TrimSpace(req.Name)
	req.Host = strings.TrimSpace(req.Host)
	req.Database = strings.TrimSpace(req.Database)
	req.Username = strings.TrimSpace(req.Username)
	req.SSLMode = strings.TrimSpace(req.SSLMode)
	if req.Name == "" || req.Host == "" || req.Database == "" || req.Username == "" {
		writeError(w, http.StatusBadRequest, "invalid_request", "name, host, database, and username are required")
		return
	}
	if req.Port == 0 {
		req.Port = 5432
	}
	if req.SSLMode == "" {
		req.SSLMode = "require"
	}

	cfg := connectors.PostgresConfig{
		Host: req.Host, Port: req.Port, Database: req.Database,
		Username: req.Username, Password: req.Password, SSLMode: req.SSLMode,
	}

	// 1) Connect and prove the session is read-only, 2) discover the schema,
	// 3) profile a bounded sample — all before persisting anything, so only a
	// working, read-only source is ever stored.
	conn, err := connectors.NewPostgres(r.Context(), cfg, connectors.DefaultLimits)
	if err != nil {
		writeError(w, http.StatusBadRequest, "connection_failed", "could not open a connection: "+err.Error())
		return
	}
	defer conn.Close()

	if err := conn.TestConnection(r.Context()); err != nil {
		writeError(w, http.StatusBadRequest, "connection_failed", "could not connect read-only: "+err.Error())
		return
	}
	disc, err := s.discoverPostgres(r.Context(), conn)
	if err != nil {
		s.logger.WarnContext(r.Context(), "postgres introspection failed", "error", err)
		writeError(w, http.StatusBadGateway, "introspection_failed", "connected, but schema discovery failed: "+err.Error())
		return
	}

	credBlob, err := s.encryptPGCredentials(req.Password)
	if err != nil {
		s.internalError(w, r, "encrypt credentials", err)
		return
	}

	source, err := s.store.CreateDataSource(r.Context(), store.CreateDataSourceInput{
		OrgID:         caller.Session.OrganizationID,
		ActorUserID:   caller.User.ID,
		Name:          req.Name,
		Kind:          "postgres",
		Host:          req.Host,
		Port:          req.Port,
		Database:      req.Database,
		DBUsername:    req.Username,
		SSLMode:       req.SSLMode,
		Credentials:   credBlob,
		CorrelationID: logging.CorrelationID(r.Context()),
	})
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "conflict", err.Error())
		return
	}
	if err != nil {
		s.internalError(w, r, "create source", err)
		return
	}

	if err := s.store.SaveDiscoveredSchema(r.Context(), caller.Session.OrganizationID,
		caller.User.ID, source.ID, disc, logging.CorrelationID(r.Context())); err != nil {
		s.internalError(w, r, "save schema", err)
		return
	}

	detail, err := s.store.DataSourceByID(r.Context(), caller.Session.OrganizationID, caller.User.ID, source.ID)
	if err != nil {
		s.internalError(w, r, "reload source", err)
		return
	}
	writeJSON(w, http.StatusCreated, detail)
}

// --- Re-sync an existing Postgres source --------------------------------

func (s *Server) handleSyncSource(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	orgID := caller.Session.OrganizationID
	sourceID := r.PathValue("id")

	detail, err := s.store.DataSourceByID(r.Context(), orgID, caller.User.ID, sourceID)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no data source with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "load source", err)
		return
	}
	if detail.Source.Kind != "postgres" {
		writeError(w, http.StatusBadRequest, "invalid_request", "only database sources can be re-synced")
		return
	}
	if s.cipher == nil {
		writeError(w, http.StatusServiceUnavailable, "encryption_unavailable",
			"credential encryption is not configured; set DATA_ENCRYPTION_KEY")
		return
	}

	password, err := s.decryptPGCredentials(r.Context(), orgID, caller.User.ID, sourceID)
	if err != nil {
		s.internalError(w, r, "decrypt credentials", err)
		return
	}
	cfg := connectors.PostgresConfig{
		Host: detail.Source.Host, Port: detail.Source.Port, Database: detail.Source.Database,
		Username: detail.Source.DBUsername, Password: password, SSLMode: detail.Source.SSLMode,
	}
	conn, err := connectors.NewPostgres(r.Context(), cfg, connectors.DefaultLimits)
	if err == nil {
		err = conn.TestConnection(r.Context())
	}
	if err != nil {
		_ = s.store.SetSourceStatus(r.Context(), orgID, caller.User.ID, sourceID, "error", err.Error(),
			logging.CorrelationID(r.Context()))
		writeError(w, http.StatusBadGateway, "connection_failed", "could not connect: "+err.Error())
		return
	}
	defer conn.Close()

	disc, err := s.discoverPostgres(r.Context(), conn)
	if err != nil {
		_ = s.store.SetSourceStatus(r.Context(), orgID, caller.User.ID, sourceID, "error", err.Error(),
			logging.CorrelationID(r.Context()))
		writeError(w, http.StatusBadGateway, "introspection_failed", "schema discovery failed: "+err.Error())
		return
	}
	if err := s.store.SaveDiscoveredSchema(r.Context(), orgID, caller.User.ID, sourceID, disc,
		logging.CorrelationID(r.Context())); err != nil {
		s.internalError(w, r, "save schema", err)
		return
	}

	out, err := s.store.DataSourceByID(r.Context(), orgID, caller.User.ID, sourceID)
	if err != nil {
		s.internalError(w, r, "reload source", err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// --- Import a file -------------------------------------------------------

func (s *Server) handleImportFile(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())

	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_upload", "could not read upload (max 32 MiB): "+err.Error())
		return
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_upload", "a file field is required")
		return
	}
	defer file.Close()

	data, err := io.ReadAll(file)
	if err != nil {
		s.internalError(w, r, "read upload", err)
		return
	}

	parsed, err := fileimport.Parse(header.Filename, data)
	if errors.Is(err, fileimport.ErrEmpty) {
		writeError(w, http.StatusBadRequest, "empty_file", "the file has no header row")
		return
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "parse_failed", err.Error())
		return
	}

	name := strings.TrimSpace(r.FormValue("name"))
	if name == "" {
		name = parsed.Name
	}

	dataset := buildFileDiscovery(parsed)
	src, ds, err := s.store.ImportFile(r.Context(), store.ImportFileInput{
		OrgID:         caller.Session.OrganizationID,
		ActorUserID:   caller.User.ID,
		SourceName:    name,
		Dataset:       dataset,
		Rows:          parsed.Rows,
		CorrelationID: logging.CorrelationID(r.Context()),
	})
	if errors.Is(err, store.ErrConflict) {
		writeError(w, http.StatusConflict, "conflict", err.Error())
		return
	}
	if err != nil {
		s.internalError(w, r, "import file", err)
		return
	}

	detail, err := s.store.DataSourceByID(r.Context(), caller.Session.OrganizationID, caller.User.ID, src.ID)
	if err != nil {
		s.internalError(w, r, "reload source", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"source":     detail.Source,
		"datasets":   detail.Datasets,
		"dataset_id": ds.ID,
		"truncated":  parsed.Truncated,
	})
}

// --- Delete --------------------------------------------------------------

func (s *Server) handleDeleteSource(w http.ResponseWriter, r *http.Request) {
	caller := callerFromContext(r.Context())
	err := s.store.DeleteDataSource(r.Context(), caller.Session.OrganizationID, caller.User.ID,
		r.PathValue("id"), logging.CorrelationID(r.Context()))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "no data source with that id")
		return
	}
	if err != nil {
		s.internalError(w, r, "delete source", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// --- Helpers -------------------------------------------------------------

func (s *Server) encryptPGCredentials(password string) ([]byte, error) {
	payload, err := json.Marshal(pgCredentials{Password: password})
	if err != nil {
		return nil, err
	}
	return s.cipher.Encrypt(payload)
}

func (s *Server) decryptPGCredentials(ctx context.Context, orgID, userID, sourceID string) (string, error) {
	blob, err := s.store.Credentials(ctx, orgID, userID, sourceID)
	if err != nil {
		return "", err
	}
	plain, err := s.cipher.Decrypt(blob)
	if err != nil {
		return "", err
	}
	var creds pgCredentials
	if err := json.Unmarshal(plain, &creds); err != nil {
		return "", err
	}
	return creds.Password, nil
}

// discoverPostgres introspects the source and profiles a bounded sample of each
// table, returning a store-ready Discovery.
func (s *Server) discoverPostgres(ctx context.Context, conn *connectors.Postgres) (store.Discovery, error) {
	schema, err := conn.IntrospectSchema(ctx)
	if err != nil {
		return store.Discovery{}, err
	}

	var disc store.Discovery
	for _, tbl := range schema.Tables {
		profiles := s.profileTable(ctx, conn, tbl)
		d := store.DiscoveredDataset{
			SchemaName:  tbl.Schema,
			TableName:   tbl.Name,
			DisplayName: tbl.Name,
			Kind:        tbl.Kind,
			RowCount:    tbl.RowCount,
		}
		hasPK := false
		for _, col := range tbl.Columns {
			if col.IsPrimaryKey {
				hasPK = true
			}
			dc := store.DiscoveredColumn{
				Name: col.Name, Ordinal: col.Ordinal, DataType: col.DataType,
				SourceType: col.SourceType, Nullable: col.Nullable, IsPrimaryKey: col.IsPrimaryKey,
			}
			if p, ok := profiles[col.Name]; ok {
				nc, dcnt := p.NullCount, p.DistinctCount
				dc.NullCount = &nc
				dc.DistinctCount = &dcnt
				dc.SampleValues = p.SampleValues
				dc.QualityFlags = p.QualityFlags
				d.ProfiledRows = p.SampledRows
			}
			d.Columns = append(d.Columns, dc)
		}
		d.QualityFlags = datasetQualityFlags(tbl.Kind, hasPK, tbl.RowCount)
		disc.Datasets = append(disc.Datasets, d)
	}

	for _, rel := range schema.Relationships {
		disc.Relationships = append(disc.Relationships, store.DiscoveredRelationship{
			ConstraintName: rel.ConstraintName,
			FromSchema:     rel.FromSchema, FromTable: rel.FromTable, FromColumn: rel.FromColumn,
			ToSchema: rel.ToSchema, ToTable: rel.ToTable, ToColumn: rel.ToColumn,
		})
	}
	return disc, nil
}

// profileTable samples a table and returns per-column profiles. A failure to
// sample one table (e.g. a permission quirk on a view) is non-fatal: schema
// discovery still succeeds, just without that table's profile.
func (s *Server) profileTable(ctx context.Context, conn *connectors.Postgres, tbl connectors.Table) map[string]connectors.ColumnProfile {
	sql := fmt.Sprintf(`SELECT * FROM %s.%s`, quoteIdent(tbl.Schema), quoteIdent(tbl.Name))
	res, err := conn.RunQuery(ctx, sql, nil, connectors.Limits{MaxRows: profileRowSample})
	if err != nil {
		s.logger.DebugContext(ctx, "profile sample failed", "table", tbl.Name, "error", err)
		return nil
	}
	return connectors.ProfileSample(res)
}

// quoteIdent double-quotes a SQL identifier, escaping embedded quotes. The
// schema/table names come from the source's own catalog, not user input, but we
// quote defensively regardless.
func quoteIdent(ident string) string {
	return `"` + strings.ReplaceAll(ident, `"`, `""`) + `"`
}

// datasetQualityFlags derives dataset-level data-quality signals.
func datasetQualityFlags(kind string, hasPK bool, rowCount *int64) []string {
	flags := []string{}
	if kind == "table" && !hasPK {
		flags = append(flags, "no_primary_key")
	}
	if rowCount != nil && *rowCount == 0 {
		flags = append(flags, "empty")
	}
	return flags
}

// buildFileDiscovery turns a parsed file into a store DiscoveredDataset with a
// full profile (files are small enough to profile completely).
func buildFileDiscovery(parsed *fileimport.Dataset) store.DiscoveredDataset {
	rowCount := int64(len(parsed.Rows))
	d := store.DiscoveredDataset{
		TableName:    parsed.Name,
		DisplayName:  parsed.Name,
		Kind:         "file",
		RowCount:     &rowCount,
		ProfiledRows: len(parsed.Rows),
	}

	// Profile by reusing the sample profiler over all rows.
	res := connectors.QueryResult{Columns: make([]string, len(parsed.Columns)), Rows: parsed.Rows}
	for i, c := range parsed.Columns {
		res.Columns[i] = c.Name
	}
	profiles := connectors.ProfileSample(res)

	for i, c := range parsed.Columns {
		dc := store.DiscoveredColumn{
			Name: c.Name, Ordinal: i + 1, DataType: c.DataType, SourceType: c.DataType, Nullable: true,
		}
		if p, ok := profiles[c.Name]; ok {
			nc, dcnt := p.NullCount, p.DistinctCount
			dc.NullCount = &nc
			dc.DistinctCount = &dcnt
			dc.SampleValues = p.SampleValues
			dc.QualityFlags = p.QualityFlags
		}
		d.Columns = append(d.Columns, dc)
	}
	d.QualityFlags = datasetQualityFlags("file", false, &rowCount)
	// A file has no declared primary key; that is expected, not a defect.
	d.QualityFlags = removeFlag(d.QualityFlags, "no_primary_key")
	return d
}

func removeFlag(flags []string, drop string) []string {
	out := flags[:0]
	for _, f := range flags {
		if f != drop {
			out = append(out, f)
		}
	}
	return out
}

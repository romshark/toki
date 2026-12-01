// Package indexdb provides a SQLite-based index database for the Toki editor.
// It caches translation data so the editor can start quickly when the project
// files haven't changed, and persists edits independently of the .arb files.
package indexdb

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	sqinn "github.com/cvilsmeier/sqinn-go/v2"
	"github.com/romshark/toki/internal/codeparse"
	"github.com/romshark/toki/internal/config"
)

// DB wraps a sqinn-go SQLite connection for the index database.
type DB struct {
	sq   *sqinn.Sqinn
	path string
}

// Catalog represents a locale catalog stored in the index DB.
type Catalog struct {
	Locale          string
	IsDefault       bool
	MessagesCorrupt int
	MessagesMissing int
}

// TIK represents a translation key stored in the index DB.
type TIK struct {
	ID          string
	Raw         string
	Description string
	Domain      string // Fully qualified domain name (e.g. "myapp.storefront").
}

// Occurrence represents a TIK's position in the source code.
type Occurrence struct {
	TIKID  string
	File   string // Relative to the project directory unless outside of it.
	Line   int
	Column int
}

// Message represents a single ICU message stored in the index DB.
type Message struct {
	TIKID              string
	Locale             string
	ICUMessage         string
	OriginalICUMessage string
	IsReadOnly         bool
}

// Open opens (or creates) the index database at the given path.
// If sqinnPath is non-empty, it's used as the path to the sqinn binary;
// otherwise the default prebuilt binary is used.
func Open(dbPath, sqinnPath string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
		return nil, fmt.Errorf("creating index db directory: %w", err)
	}

	opts := sqinn.Options{Db: dbPath}
	if sqinnPath != "" {
		opts.Sqinn = sqinnPath
	}
	sq, err := sqinn.Launch(opts)
	if err != nil {
		return nil, fmt.Errorf("launching sqinn: %w", err)
	}

	if err := createSchema(sq); err != nil {
		_ = sq.Close()
		return nil, err
	}

	return &DB{sq: sq, path: dbPath}, nil
}

func createSchema(sq *sqinn.Sqinn) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS meta (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS catalog (
			locale TEXT PRIMARY KEY,
			is_default INTEGER NOT NULL DEFAULT 0,
			messages_corrupt INTEGER NOT NULL DEFAULT 0,
			messages_missing INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS tik (
			id TEXT PRIMARY KEY,
			raw TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			domain TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS occurrence (
			tik_id TEXT NOT NULL,
			file TEXT NOT NULL,
			line INTEGER NOT NULL,
			col INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS message (
			tik_id TEXT NOT NULL,
			locale TEXT NOT NULL,
			icu_message TEXT NOT NULL DEFAULT '',
			original_icu_message TEXT NOT NULL DEFAULT '',
			is_read_only INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY (tik_id, locale)
		)`,
	}
	for _, stmt := range stmts {
		if err := sq.ExecSql(stmt); err != nil {
			return fmt.Errorf("creating schema: %w", err)
		}
	}
	// FTS5 search index.
	if err := sq.ExecSql(
		`CREATE VIRTUAL TABLE IF NOT EXISTS search_index ` +
			`USING fts5(tik_id UNINDEXED, content)`,
	); err != nil {
		return fmt.Errorf("creating FTS5 index: %w", err)
	}

	// Migrations for existing databases.
	migrations := []string{
		`ALTER TABLE catalog ADD COLUMN messages_corrupt INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE tik ADD COLUMN domain TEXT NOT NULL DEFAULT ''`,
		`ALTER TABLE catalog ADD COLUMN messages_missing INTEGER NOT NULL DEFAULT 0`,
		// The editor names the locales in the language of its interface.
		`ALTER TABLE catalog DROP COLUMN name`,
	}
	for _, m := range migrations {
		_ = sq.ExecSql(m) // Ignore "duplicate column" and "no such column" errors.
	}
	return nil
}

// SchemaVersion is incremented when the index DB schema or detection logic
// changes in a way that requires a full rebuild of the cached data.
const SchemaVersion = "5"

// getMeta returns the value of key in the meta table, or "" if none.
func (db *DB) getMeta(key string) (string, error) {
	rows, err := db.sq.QueryRows(
		"SELECT value FROM meta WHERE key = ?",
		[]sqinn.Value{sqinn.StringValue(key)},
		[]byte{sqinn.ValString},
	)
	if err != nil {
		return "", err
	}
	if len(rows) == 0 {
		return "", nil
	}
	return rows[0][0].String, nil
}

// setMeta stores value under key in the meta table.
func (db *DB) setMeta(key, value string) error {
	return db.sq.ExecParams(
		"INSERT OR REPLACE INTO meta (key, value) VALUES (?, ?)",
		1, 2,
		[]sqinn.Value{sqinn.StringValue(key), sqinn.StringValue(value)},
	)
}

// GetSchemaVersion returns the stored schema version, or "" if none.
func (db *DB) GetSchemaVersion() string {
	v, _ := db.getMeta("schema_version")
	return v
}

// SetSchemaVersion stores the schema version.
func (db *DB) SetSchemaVersion(version string) error {
	return db.setMeta("schema_version", version)
}

// GetTokiVersion returns the stored toki version, or "" if none.
func (db *DB) GetTokiVersion() string {
	v, _ := db.getMeta("toki_version")
	return v
}

// SetTokiVersion stores the toki version.
func (db *DB) SetTokiVersion(version string) error {
	return db.setMeta("toki_version", version)
}

// GetLocaleOrder returns the order of the locales that the user set in
// the editor, or nil if none.
func (db *DB) GetLocaleOrder() ([]string, error) {
	v, err := db.getMeta("locale_order")
	if err != nil {
		return nil, fmt.Errorf("querying locale order: %w", err)
	}
	if v == "" {
		return nil, nil
	}
	return strings.Split(v, ","), nil
}

// SetLocaleOrder stores the order of the locales. BCP 47 tags contain no
// commas, which separate them.
func (db *DB) SetLocaleOrder(locales []string) error {
	return db.setMeta("locale_order", strings.Join(locales, ","))
}

// Close terminates the sqinn subprocess and releases resources.
func (db *DB) Close() error {
	return db.sq.Close()
}

// GetChecksum returns the stored project checksum, or "" if none.
// See [ComputeChecksum].
func (db *DB) GetChecksum() (string, error) {
	v, err := db.getMeta("checksum")
	if err != nil {
		return "", fmt.Errorf("querying checksum: %w", err)
	}
	return v, nil
}

// SetChecksum stores the project checksum.
func (db *DB) SetChecksum(checksum string) error {
	return db.setMeta("checksum", checksum)
}

// Clear removes all data from the database (catalogs, TIKs, occurrences,
// messages, search index) but preserves the meta table.
func (db *DB) Clear() error {
	for _, table := range []string{
		"search_index", "message", "occurrence", "tik", "catalog",
	} {
		if err := db.sq.ExecSql("DELETE FROM " + table); err != nil {
			return fmt.Errorf("clearing %s: %w", table, err)
		}
	}
	return nil
}

// InsertSearchEntry adds a TIK's searchable content to the FTS5 index.
// The content should be a concatenation of all searchable text
// (TIK raw, description, ICU messages).
func (db *DB) InsertSearchEntry(tikID, content string) error {
	return db.sq.ExecParams(
		"INSERT INTO search_index (tik_id, content) VALUES (?, ?)",
		1, 2,
		[]sqinn.Value{
			sqinn.StringValue(tikID),
			sqinn.StringValue(content),
		},
	)
}

// UpdateSearchEntry replaces a TIK's searchable content in the FTS5 index.
// See [DB.InsertSearchEntry].
func (db *DB) UpdateSearchEntry(tikID, content string) error {
	return db.sq.ExecParams(
		"UPDATE search_index SET content = ? WHERE tik_id = ?",
		1, 2,
		[]sqinn.Value{
			sqinn.StringValue(content),
			sqinn.StringValue(tikID),
		},
	)
}

// SearchTIKs returns the IDs of all TIKs matching query, best matches first.
func (db *DB) SearchTIKs(query string) ([]string, error) {
	rows, err := db.sq.QueryRows(
		"SELECT tik_id FROM search_index WHERE search_index MATCH ? ORDER BY rank",
		[]sqinn.Value{sqinn.StringValue(ftsQuery(query))},
		[]byte{sqinn.ValString},
	)
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row[0].String
	}
	return ids, nil
}

// ftsQuery converts a user search string into an FTS5 query.
// Each word gets a * suffix for prefix matching, joined with AND.
func ftsQuery(q string) string {
	words := strings.Fields(q)
	if len(words) == 0 {
		return q
	}
	for i, w := range words {
		// Escape double quotes to prevent FTS5 syntax injection.
		w = strings.ReplaceAll(w, `"`, `""`)
		words[i] = `"` + w + `"*`
	}
	return strings.Join(words, " ")
}

// InsertCatalog inserts a catalog into the database.
func (db *DB) InsertCatalog(c Catalog) error {
	isDefault := 0
	if c.IsDefault {
		isDefault = 1
	}
	return db.sq.ExecParams(
		"INSERT OR REPLACE INTO catalog "+
			"(locale, is_default, messages_corrupt, messages_missing) "+
			"VALUES (?, ?, ?, ?)",
		1, 4,
		[]sqinn.Value{
			sqinn.StringValue(c.Locale),
			sqinn.Int32Value(isDefault),
			sqinn.Int32Value(c.MessagesCorrupt),
			sqinn.Int32Value(c.MessagesMissing),
		},
	)
}

// InsertTIK inserts a TIK into the database.
func (db *DB) InsertTIK(t TIK) error {
	return db.sq.ExecParams(
		"INSERT OR REPLACE INTO tik (id, raw, description, domain) VALUES (?, ?, ?, ?)",
		1, 4,
		[]sqinn.Value{
			sqinn.StringValue(t.ID),
			sqinn.StringValue(t.Raw),
			sqinn.StringValue(t.Description),
			sqinn.StringValue(t.Domain),
		},
	)
}

// InsertOccurrence inserts a TIK occurrence into the database.
func (db *DB) InsertOccurrence(o Occurrence) error {
	return db.sq.ExecParams(
		"INSERT INTO occurrence (tik_id, file, line, col) VALUES (?, ?, ?, ?)",
		1, 4,
		[]sqinn.Value{
			sqinn.StringValue(o.TIKID),
			sqinn.StringValue(o.File),
			sqinn.Int32Value(o.Line),
			sqinn.Int32Value(o.Column),
		},
	)
}

// InsertMessage inserts a message into the database.
func (db *DB) InsertMessage(m Message) error {
	isReadOnly := 0
	if m.IsReadOnly {
		isReadOnly = 1
	}
	return db.sq.ExecParams(
		"INSERT OR REPLACE INTO message "+
			"(tik_id, locale, icu_message, original_icu_message, is_read_only) "+
			"VALUES (?, ?, ?, ?, ?)",
		1, 5,
		[]sqinn.Value{
			sqinn.StringValue(m.TIKID),
			sqinn.StringValue(m.Locale),
			sqinn.StringValue(m.ICUMessage),
			sqinn.StringValue(m.OriginalICUMessage),
			sqinn.Int32Value(isReadOnly),
		},
	)
}

// UpdateMessage updates only the icu_message for a given tik_id and locale.
func (db *DB) UpdateMessage(tikID, locale, icuMessage string) error {
	return db.sq.ExecParams(
		"UPDATE message SET icu_message = ? WHERE tik_id = ? AND locale = ?",
		1, 3,
		[]sqinn.Value{
			sqinn.StringValue(icuMessage),
			sqinn.StringValue(tikID),
			sqinn.StringValue(locale),
		},
	)
}

// CommitMessages sets original_icu_message = icu_message for all messages,
// marking them as committed (no longer changed).
func (db *DB) CommitMessages() error {
	return db.sq.ExecSql("UPDATE message SET original_icu_message = icu_message")
}

// LoadCatalogs returns all catalogs from the database.
func (db *DB) LoadCatalogs() ([]Catalog, error) {
	rows, err := db.sq.QueryRows(
		"SELECT locale, is_default, messages_corrupt, messages_missing "+
			"FROM catalog ORDER BY is_default DESC, locale",
		nil,
		[]byte{sqinn.ValString, sqinn.ValInt32, sqinn.ValInt32, sqinn.ValInt32},
	)
	if err != nil {
		return nil, fmt.Errorf("loading catalogs: %w", err)
	}
	catalogs := make([]Catalog, len(rows))
	for i, row := range rows {
		catalogs[i] = Catalog{
			Locale:          row[0].String,
			IsDefault:       row[1].Int32 != 0,
			MessagesCorrupt: row[2].Int32,
			MessagesMissing: row[3].Int32,
		}
	}
	return catalogs, nil
}

// LoadTIKs returns all TIKs from the database, sorted by ID.
func (db *DB) LoadTIKs() ([]TIK, error) {
	rows, err := db.sq.QueryRows(
		"SELECT id, raw, description, domain FROM tik ORDER BY id",
		nil,
		[]byte{sqinn.ValString, sqinn.ValString, sqinn.ValString, sqinn.ValString},
	)
	if err != nil {
		return nil, fmt.Errorf("loading tiks: %w", err)
	}
	tiks := make([]TIK, len(rows))
	for i, row := range rows {
		tiks[i] = TIK{
			ID:          row[0].String,
			Raw:         row[1].String,
			Description: row[2].String,
			Domain:      row[3].String,
		}
	}
	return tiks, nil
}

// LoadOccurrences returns all TIK occurrences in insertion order.
func (db *DB) LoadOccurrences() ([]Occurrence, error) {
	rows, err := db.sq.QueryRows(
		"SELECT tik_id, file, line, col FROM occurrence ORDER BY rowid",
		nil,
		[]byte{sqinn.ValString, sqinn.ValString, sqinn.ValInt32, sqinn.ValInt32},
	)
	if err != nil {
		return nil, fmt.Errorf("loading occurrences: %w", err)
	}
	occurrences := make([]Occurrence, len(rows))
	for i, row := range rows {
		occurrences[i] = Occurrence{
			TIKID:  row[0].String,
			File:   row[1].String,
			Line:   row[2].Int32,
			Column: row[3].Int32,
		}
	}
	return occurrences, nil
}

// LoadMessages returns all messages from the database.
func (db *DB) LoadMessages() ([]Message, error) {
	rows, err := db.sq.QueryRows(
		"SELECT tik_id, locale, icu_message, original_icu_message, is_read_only "+
			"FROM message ORDER BY tik_id, locale",
		nil,
		[]byte{
			sqinn.ValString, sqinn.ValString, sqinn.ValString, sqinn.ValString,
			sqinn.ValInt32,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("loading messages: %w", err)
	}
	msgs := make([]Message, len(rows))
	for i, row := range rows {
		msgs[i] = Message{
			TIKID:              row[0].String,
			Locale:             row[1].String,
			ICUMessage:         row[2].String,
			OriginalICUMessage: row[3].String,
			IsReadOnly:         row[4].Int32 != 0,
		}
	}
	return msgs, nil
}

// ChangedMessages returns messages where icu_message differs from original.
func (db *DB) ChangedMessages() ([]Message, error) {
	rows, err := db.sq.QueryRows(
		"SELECT tik_id, locale, icu_message, original_icu_message, is_read_only "+
			"FROM message WHERE icu_message != original_icu_message",
		nil,
		[]byte{
			sqinn.ValString, sqinn.ValString, sqinn.ValString, sqinn.ValString,
			sqinn.ValInt32,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("loading changed messages: %w", err)
	}
	msgs := make([]Message, len(rows))
	for i, row := range rows {
		msgs[i] = Message{
			TIKID:              row[0].String,
			Locale:             row[1].String,
			ICUMessage:         row[2].String,
			OriginalICUMessage: row[3].String,
			IsReadOnly:         row[4].Int32 != 0,
		}
	}
	return msgs, nil
}

// BeginTx starts a transaction.
func (db *DB) BeginTx() error {
	return db.sq.ExecSql("BEGIN IMMEDIATE")
}

// Commit commits the current transaction.
func (db *DB) Commit() error {
	return db.sq.ExecSql("COMMIT")
}

// Rollback rolls back the current transaction.
func (db *DB) Rollback() error {
	return db.sq.ExecSql("ROLLBACK")
}

// ComputeChecksum computes a SHA-256 checksum over the project files a scan
// reads: Go sources, .arb catalogs, domain files, the project file and the files
// that plugins read. It walks modDir the way the go command matches "./...",
// skipping directories whose names start with "." or "_", testdata and
// node_modules directories and nested modules.
func ComputeChecksum(modDir string) (string, error) {
	project, err := config.ReadProject(modDir)
	if err != nil {
		return "", err
	}
	// The plugins read the files of their extensions, configuration files, as
	// tsconfig.json, and any file in the source directory of a project that the
	// project file names.
	readByPlugin := func(path string) bool {
		ext := filepath.Ext(path)
		for _, p := range project.Plugins {
			if slices.Contains(p.Extensions, ext) {
				return true
			}
			if p.Source == "" {
				continue
			}
			rel, err := filepath.Rel(filepath.Join(modDir, p.Source), path)
			if err == nil && filepath.IsLocal(rel) {
				return true
			}
		}
		return ext == ".json"
	}
	h := sha256.New()
	err = filepath.WalkDir(modDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // Skip inaccessible directories.
		}
		name := d.Name()
		if d.IsDir() {
			if path == modDir {
				return nil
			}
			if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") ||
				name == "testdata" || name == "node_modules" {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
				return filepath.SkipDir // Nested module.
			}
			return nil
		}
		ext := filepath.Ext(name)
		if !d.Type().IsRegular() ||
			(ext != ".go" && ext != ".arb" && name != codeparse.DomainFileName &&
				name != config.ProjectFileName && !readByPlugin(path)) {
			return nil
		}
		f, err := os.Open(path)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		// Write the path as separator to avoid collisions.
		_, _ = io.WriteString(h, strings.TrimPrefix(path, modDir))
		_, _ = io.WriteString(h, "\x00")
		if _, err := io.Copy(h, f); err != nil {
			return fmt.Errorf("reading %s: %w", path, err)
		}
		_, _ = io.WriteString(h, "\x00")
		return nil
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

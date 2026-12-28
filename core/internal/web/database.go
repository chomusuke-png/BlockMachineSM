package web

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"minecraft-manager/internal/logx"
	"minecraft-manager/internal/private"
)

// cada paso se aplica una sola vez y no se cambia despues de publicado: los
// nuevos van al final. tienen que dejarle a la version anterior lo que usa,
// porque si una actualizacion no abre se vuelve a ella con la misma base
var schema = []string{`
CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL) WITHOUT ROWID;

CREATE TABLE roles (
	id   TEXT PRIMARY KEY,
	name TEXT NOT NULL
);
CREATE TABLE role_permissions (
	role_id    TEXT NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
	permission TEXT NOT NULL,
	PRIMARY KEY (role_id, permission)
) WITHOUT ROWID;

CREATE TABLE users (
	id            INTEGER PRIMARY KEY,
	username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
	password_hash TEXT NOT NULL,
	epoch         TEXT NOT NULL,
	admin         INTEGER NOT NULL DEFAULT 0,
	must_change   INTEGER NOT NULL DEFAULT 0,
	totp_secret   TEXT NOT NULL DEFAULT '',
	appearance    TEXT
);
CREATE TABLE recovery_codes (
	user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	hash    TEXT NOT NULL,
	PRIMARY KEY (user_id, hash)
) WITHOUT ROWID;
CREATE TABLE grants (
	user_id  INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	instance TEXT NOT NULL,
	role_id  TEXT NOT NULL REFERENCES roles(id) ON DELETE CASCADE,
	PRIMARY KEY (user_id, instance)
) WITHOUT ROWID;

CREATE TABLE sessions (
	key      TEXT PRIMARY KEY,
	username TEXT NOT NULL,
	epoch    TEXT NOT NULL,
	expires  INTEGER NOT NULL,
	device   TEXT NOT NULL,
	ip       TEXT NOT NULL,
	opened   INTEGER NOT NULL,
	seen     INTEGER NOT NULL
) WITHOUT ROWID;

CREATE TABLE audit (
	id       INTEGER PRIMARY KEY AUTOINCREMENT,
	time     INTEGER NOT NULL,
	username TEXT NOT NULL,
	ip       TEXT NOT NULL,
	action   TEXT NOT NULL,
	instance TEXT NOT NULL,
	target   TEXT NOT NULL,
	detail   TEXT NOT NULL,
	changes  TEXT NOT NULL,
	error    TEXT NOT NULL
);
CREATE INDEX audit_username ON audit (username, id);
CREATE INDEX audit_instance ON audit (instance, id);
CREATE INDEX audit_failed ON audit (id) WHERE error <> '';
`, `
CREATE TABLE events (
	id       INTEGER PRIMARY KEY AUTOINCREMENT,
	time     INTEGER NOT NULL,
	instance TEXT NOT NULL COLLATE NOCASE,
	code     TEXT NOT NULL,
	params   TEXT NOT NULL,
	username TEXT NOT NULL
);
CREATE INDEX events_instance ON events (instance, id);
`}

func openDatabase(path string) (*sql.DB, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); missing(err) {
		// sqlite acepta uno vacio, y asi nace sin que lo pueda leer cualquiera
		if err := private.WriteFile(path, nil); err != nil {
			return nil, err
		}
	}
	address := url.URL{Scheme: "file", OmitHost: true, Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/")}
	address.RawQuery = url.Values{
		"_pragma": {"busy_timeout(5000)", "journal_mode(WAL)", "foreign_keys(1)", "secure_delete(1)"},
		// una transaccion que lee y despues escribe toma el turno desde el principio
		"_txlock": {"immediate"},
	}.Encode()
	db, err := sql.Open("sqlite", address.String())
	if err != nil {
		return nil, err
	}
	// data_version solo dice si escribio otro cuando se pregunta siempre desde la
	// misma conexion
	db.SetMaxOpenConns(1)
	if err := prepareDatabase(db); err != nil {
		db.Close()
		return nil, err
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		// en Windows los dos de al lado nacen con los permisos de la carpeta
		_ = private.Protect(path + suffix)
	}
	return db, nil
}

func prepareDatabase(db *sql.DB) error {
	return inTransaction(db, func(tx *sql.Tx) error {
		var version int
		if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
			return err
		}
		for ; version < len(schema); version++ {
			if _, err := tx.Exec(schema[version]); err != nil {
				return err
			}
			if _, err := tx.Exec(fmt.Sprintf("PRAGMA user_version = %d", version+1)); err != nil {
				return err
			}
		}
		return nil
	})
}

func inTransaction(db *sql.DB, work func(*sql.Tx) error) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := work(tx); err != nil {
		return err
	}
	return tx.Commit()
}

type querier interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
}

func eachRow(db querier, query string, read func(scan func(...any) error) error, args ...any) error {
	rows, err := db.Query(query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := read(rows.Scan); err != nil {
			return err
		}
	}
	return rows.Err()
}

// cambia cuando escribe otro programa, como "msm passwd" con el panel abierto
func dataVersion(db querier) (version int64, err error) {
	err = db.QueryRow("PRAGMA data_version").Scan(&version)
	return version, err
}

func readAccounts(db querier) (accounts, error) {
	var found accounts
	err := eachRow(db, "SELECT id, name FROM roles ORDER BY rowid", func(scan func(...any) error) error {
		each := &role{Permissions: []permission{}}
		err := scan(&each.ID, &each.Name)
		found.Roles = append(found.Roles, each)
		return err
	})
	if err != nil {
		return found, err
	}
	granted := map[string][]permission{}
	err = eachRow(db, "SELECT role_id, permission FROM role_permissions", func(scan func(...any) error) error {
		var id, name string
		err := scan(&id, &name)
		granted[id] = append(granted[id], permission(name))
		return err
	})
	if err != nil {
		return found, err
	}
	for _, each := range found.Roles {
		// en el orden en que los muestra el panel
		for _, info := range grantable {
			if slices.Contains(granted[each.ID], info.ID) {
				each.Permissions = append(each.Permissions, info.ID)
			}
		}
	}

	users := map[int64]*user{}
	err = eachRow(db, "SELECT id, username, password_hash, epoch, admin, must_change, totp_secret, appearance FROM users ORDER BY id", func(scan func(...any) error) error {
		each, appearance := &user{}, sql.NullString{}
		if err := scan(&each.id, &each.Username, &each.PasswordHash, &each.Epoch, &each.Admin, &each.MustChange, &each.TOTPSecret, &appearance); err != nil {
			return err
		}
		if appearance.Valid {
			if err := json.Unmarshal([]byte(appearance.String), &each.Appearance); err != nil {
				return err
			}
		}
		found.Users, users[each.id] = append(found.Users, each), each
		return nil
	})
	if err != nil {
		return found, err
	}
	err = eachRow(db, "SELECT user_id, hash FROM recovery_codes", func(scan func(...any) error) error {
		var id int64
		var hash string
		err := scan(&id, &hash)
		if each := users[id]; each != nil {
			each.RecoveryCodes = append(each.RecoveryCodes, hash)
		}
		return err
	})
	if err != nil {
		return found, err
	}
	err = eachRow(db, "SELECT user_id, instance, role_id FROM grants", func(scan func(...any) error) error {
		var id int64
		var instance, role string
		err := scan(&id, &instance, &role)
		if each := users[id]; each != nil {
			if each.Instances == nil {
				each.Instances = map[string]string{}
			}
			each.Instances[instance] = role
		}
		return err
	})
	return found, err
}

// writeAccounts guarda solo lo que cambio: lo que sigue igual es el mismo puntero
func writeAccounts(tx *sql.Tx, before, after accounts) error {
	for _, each := range before.Users {
		if !slices.ContainsFunc(after.Users, func(kept *user) bool { return kept.id == each.id }) {
			if _, err := tx.Exec("DELETE FROM users WHERE id = ?", each.id); err != nil {
				return err
			}
		}
	}
	// los roles nuevos van antes que quien los tiene, y los borrados despues
	for _, each := range after.Roles {
		if slices.Contains(before.Roles, each) {
			continue
		}
		if err := writeRole(tx, each); err != nil {
			return err
		}
	}
	for _, each := range after.Users {
		if slices.Contains(before.Users, each) {
			continue
		}
		if err := writeUser(tx, each); err != nil {
			return err
		}
	}
	for _, each := range before.Roles {
		if after.role(each.ID) == nil {
			if _, err := tx.Exec("DELETE FROM roles WHERE id = ?", each.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

func writeRole(tx *sql.Tx, saved *role) error {
	if _, err := tx.Exec("INSERT INTO roles (id, name) VALUES (?, ?) ON CONFLICT (id) DO UPDATE SET name = excluded.name", saved.ID, saved.Name); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM role_permissions WHERE role_id = ?", saved.ID); err != nil {
		return err
	}
	for _, each := range saved.Permissions {
		if _, err := tx.Exec("INSERT OR IGNORE INTO role_permissions (role_id, permission) VALUES (?, ?)", saved.ID, string(each)); err != nil {
			return err
		}
	}
	return nil
}

func writeUser(tx *sql.Tx, saved *user) error {
	var appearance any
	if saved.Appearance != nil {
		data, err := json.Marshal(saved.Appearance)
		if err != nil {
			return err
		}
		appearance = string(data)
	}
	values := []any{saved.Username, saved.PasswordHash, saved.Epoch, saved.Admin, saved.MustChange, saved.TOTPSecret, appearance}
	if saved.id == 0 {
		result, err := tx.Exec("INSERT INTO users (username, password_hash, epoch, admin, must_change, totp_secret, appearance) VALUES (?, ?, ?, ?, ?, ?, ?)", values...)
		if err != nil {
			return err
		}
		if saved.id, err = result.LastInsertId(); err != nil {
			return err
		}
	} else if _, err := tx.Exec("UPDATE users SET username = ?, password_hash = ?, epoch = ?, admin = ?, must_change = ?, totp_secret = ?, appearance = ? WHERE id = ?", append(values, saved.id)...); err != nil {
		return err
	}

	for _, table := range []string{"recovery_codes", "grants"} {
		if _, err := tx.Exec("DELETE FROM "+table+" WHERE user_id = ?", saved.id); err != nil {
			return err
		}
	}
	for _, hash := range saved.RecoveryCodes {
		if _, err := tx.Exec("INSERT OR IGNORE INTO recovery_codes (user_id, hash) VALUES (?, ?)", saved.id, hash); err != nil {
			return err
		}
	}
	for instance, role := range saved.Instances {
		if _, err := tx.Exec("INSERT INTO grants (user_id, instance, role_id) VALUES (?, ?, ?)", saved.id, instance, role); err != nil {
			return err
		}
	}
	return nil
}

func millis(at time.Time) int64 {
	if at.IsZero() {
		return 0
	}
	return at.UnixMilli()
}

func fromMillis(at int64) time.Time {
	if at == 0 {
		return time.Time{}
	}
	return time.UnixMilli(at)
}

func readSessions(db querier) (map[string]session, error) {
	found := map[string]session{}
	err := eachRow(db, "SELECT key, username, epoch, expires, device, ip, opened, seen FROM sessions", func(scan func(...any) error) error {
		var key string
		var each session
		var expires, opened, seen int64
		err := scan(&key, &each.Username, &each.Epoch, &expires, &each.Device, &each.IP, &opened, &seen)
		each.Expires, each.Opened, each.Seen = fromMillis(expires), fromMillis(opened), fromMillis(seen)
		found[key] = each
		return err
	})
	return found, err
}

func writeSessions(tx *sql.Tx, sessions map[string]session) error {
	if _, err := tx.Exec("DELETE FROM sessions"); err != nil {
		return err
	}
	for key, each := range sessions {
		if _, err := tx.Exec("INSERT INTO sessions (key, username, epoch, expires, device, ip, opened, seen) VALUES (?, ?, ?, ?, ?, ?, ?, ?)",
			key, each.Username, each.Epoch, millis(each.Expires), each.Device, each.IP, millis(each.Opened), millis(each.Seen)); err != nil {
			return err
		}
	}
	return nil
}

const (
	oldUsersFile    = "panel_users.json"
	oldSessionsFile = "panel_sessions.json"
	filesRetired    = "files_retired"
)

func (a *auth) besideDatabase(name string) string { return filepath.Join(filepath.Dir(a.path), name) }

func (a *auth) filesRetired() (bool, error) {
	var value string
	err := a.db.QueryRow("SELECT value FROM meta WHERE key = ?", filesRetired).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// importFiles pasa a la base las cuentas que las versiones hasta la 3.2.0
// guardaban en archivos. mientras no se llame a retireFiles los archivos mandan:
// si esta version no llega a abrir se vuelve a la anterior, que los sigue usando
func (a *auth) importFiles() error {
	retired, err := a.filesRetired()
	if err != nil {
		return err
	}
	path := a.besideDatabase(oldUsersFile)
	if retired {
		if _, err := os.Stat(path); err == nil {
			logx.Warn("%s no se usa: las cuentas del panel están en %s.", path, a.path)
		}
		return nil
	}
	if err := importOldest(filepath.Dir(a.path)); err != nil {
		return err
	}
	data, err := os.ReadFile(path)
	if missing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var stored accounts
	if err := json.Unmarshal(data, &stored); err != nil {
		return err
	}
	sessions := map[string]session{}
	// sin las sesiones guardadas solo hay que volver a entrar
	if data, err := os.ReadFile(a.besideDatabase(oldSessionsFile)); err == nil && json.Unmarshal(data, &sessions) != nil {
		sessions = map[string]session{}
	}

	return inTransaction(a.db, func(tx *sql.Tx) error {
		for _, table := range []string{"users", "roles"} {
			if _, err := tx.Exec("DELETE FROM " + table); err != nil {
				return err
			}
		}
		if err := writeAccounts(tx, accounts{}, stored.sound()); err != nil {
			return err
		}
		return writeSessions(tx, sessions)
	})
}

// sound deja lo que valia del archivo, que se podia editar a mano: de los
// repetidos contaba el primero, y un rol que no existe no daba permisos
func (f accounts) sound() accounts {
	var clean accounts
	for _, each := range f.Roles {
		if each != nil && clean.role(each.ID) == nil {
			clean.Roles = append(clean.Roles, each)
		}
	}
	for _, each := range f.Users {
		if each == nil || slices.ContainsFunc(clean.Users, func(kept *user) bool { return strings.EqualFold(kept.Username, each.Username) }) {
			continue
		}
		kept := each.clone()
		for instance, id := range each.Instances {
			if clean.role(id) == nil {
				delete(kept.Instances, instance)
			}
		}
		clean.Users = append(clean.Users, kept)
	}
	return clean
}

// retireFiles deja los archivos de lado cuando ya no se va a volver a la version
// anterior. el de las cuentas queda con .bak
func (a *auth) retireFiles() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if retired, err := a.filesRetired(); retired || err != nil {
		return err
	}
	if _, err := a.db.Exec("INSERT INTO meta (key, value) VALUES (?, '1')", filesRetired); err != nil {
		return err
	}
	path := a.besideDatabase(oldUsersFile)
	if _, err := os.Stat(path); err == nil {
		if err := os.Rename(path, path+".bak"); err != nil {
			logx.Warn("No se pudo renombrar %s, que ya no se usa: %v", path, err)
		} else {
			// hasta la 3.2.0 en Windows lo podia leer cualquier cuenta
			_ = private.Protect(path + ".bak")
			logx.Success("Las cuentas del panel pasaron a %s. Las de antes quedaron en %s.", a.path, path+".bak")
		}
	}
	_ = os.Remove(a.besideDatabase(oldSessionsFile))
	return nil
}

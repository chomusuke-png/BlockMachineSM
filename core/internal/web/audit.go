package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"minecraft-manager/internal/i18n"
	"minecraft-manager/internal/logx"
)

const (
	auditKept = 180 * 24 * time.Hour
	// los fallidos tienen su propio tope: quien prueba contraseñas no puede llenar
	// el registro ni empujar lo demas
	auditMaxFailed = 5000
	auditMax       = 200_000
	auditPruning   = 500
	auditPage      = 50
	auditMaxDetail = 500
)

// auditEntry es algo que hizo una cuenta. sin usuario ni IP se hizo desde la
// consola del equipo, y sin usuario pero con IP no se sabe quien era
type auditEntry struct {
	ID       int64
	Time     time.Time
	Username string
	IP       string
	// la primera parte, hasta el punto, es el tipo con que se filtra
	Action   string
	Instance string
	Target   string
	Detail   string
	Changes  []string
	Failure  *i18n.Error
}

type auditKey struct{}

// audited es donde un handler anota sobre que se hizo. nunca lleva contraseñas ni
// claves. si la ruta no se registra, lo anotado se descarta
func audited(r *http.Request) *auditEntry {
	if entry, ok := r.Context().Value(auditKey{}).(*auditEntry); ok {
		return entry
	}
	return &auditEntry{}
}

func (e *auditEntry) about(target, detail string) { e.Target, e.Detail = target, detail }

func (e *auditEntry) changed(name string, really bool) {
	if really {
		e.Changes = append(e.Changes, name)
	}
}

func (e *auditEntry) fail(err error) {
	_, body := toAPIError(err, i18n.Default)
	params := i18n.Params{}
	for name, value := range body.Params {
		// guardado como JSON, un error quedaria vacio
		if cause, ok := value.(error); ok {
			value = cause.Error()
		}
		params[name] = value
	}
	e.Failure = i18n.NewError(body.Code, params)
}

func clipped(text string) string {
	if runes := []rune(text); len(runes) > auditMaxDetail {
		return string(runes[:auditMaxDetail]) + "…"
	}
	return text
}

type auditLog struct {
	db *sql.DB

	mu      sync.Mutex
	written int
}

// add no devuelve el error porque lo que se registra ya paso
func (l *auditLog) add(entry auditEntry) {
	if entry.Time.IsZero() {
		entry.Time = time.Now()
	}
	failure := ""
	if entry.Failure != nil {
		data, err := json.Marshal(map[string]any{"code": entry.Failure.Code, "params": entry.Failure.Params})
		if err != nil {
			data, _ = json.Marshal(map[string]any{"code": entry.Failure.Code})
		}
		failure = string(data)
	}
	_, err := l.db.Exec("INSERT INTO audit (time, username, ip, action, instance, target, detail, changes, error) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		millis(entry.Time), entry.Username, entry.IP, entry.Action, entry.Instance, clipped(entry.Target), clipped(entry.Detail), strings.Join(entry.Changes, ","), failure)
	if err != nil {
		logx.Warn("No se pudo anotar en el registro del panel: %v", err)
		return
	}
	l.mu.Lock()
	l.written++
	due := l.written%auditPruning == 0
	l.mu.Unlock()
	if due {
		l.prune(entry.Time)
	}
}

func (l *auditLog) prune(now time.Time) {
	for _, each := range []struct {
		query string
		value int64
	}{
		{"DELETE FROM audit WHERE time < ?", millis(now.Add(-auditKept))},
		{"DELETE FROM audit WHERE error <> '' AND id <= (SELECT id FROM audit WHERE error <> '' ORDER BY id DESC LIMIT 1 OFFSET ?)", auditMaxFailed},
		{"DELETE FROM audit WHERE id <= (SELECT id FROM audit ORDER BY id DESC LIMIT 1 OFFSET ?)", auditMax},
	} {
		if _, err := l.db.Exec(each.query, each.value); err != nil {
			logx.Warn("No se pudo limpiar el registro del panel: %v", err)
			return
		}
	}
}

type auditFilter struct {
	username, instance, kind string
	failed                   bool
	before                   int64
}

func (l *auditLog) find(filter auditFilter, limit int) ([]auditEntry, error) {
	where, args := []string{"1"}, []any{}
	add := func(condition string, value any) {
		where, args = append(where, condition), append(args, value)
	}
	if filter.username != "" {
		add("username = ?", filter.username)
	}
	if filter.instance != "" {
		add("instance = ?", filter.instance)
	}
	if filter.kind != "" {
		add("substr(action, 1, instr(action, '.') - 1) = ?", filter.kind)
	}
	if filter.failed {
		where = append(where, "error <> ''")
	}
	if filter.before > 0 {
		add("id < ?", filter.before)
	}
	found := []auditEntry{}
	err := eachRow(l.db, "SELECT id, time, username, ip, action, instance, target, detail, changes, error FROM audit WHERE "+strings.Join(where, " AND ")+" ORDER BY id DESC LIMIT ?", func(scan func(...any) error) error {
		var each auditEntry
		var at int64
		var changes, failure string
		if err := scan(&each.ID, &at, &each.Username, &each.IP, &each.Action, &each.Instance, &each.Target, &each.Detail, &changes, &failure); err != nil {
			return err
		}
		each.Time = fromMillis(at)
		if changes != "" {
			each.Changes = strings.Split(changes, ",")
		}
		if failure != "" {
			var stored struct {
				Code   string      `json:"code"`
				Params i18n.Params `json:"params"`
			}
			if err := json.Unmarshal([]byte(failure), &stored); err != nil {
				return err
			}
			each.Failure = i18n.NewError(stored.Code, stored.Params)
		}
		found = append(found, each)
		return nil
	}, append(args, limit)...)
	return found, err
}

func (l *auditLog) distinct(column string) ([]string, error) {
	found := []string{}
	err := eachRow(l.db, "SELECT DISTINCT "+column+" FROM audit WHERE "+column+" <> '' ORDER BY "+column+" COLLATE NOCASE", func(scan func(...any) error) error {
		var each string
		err := scan(&each)
		found = append(found, each)
		return err
	})
	return found, err
}

// begin arma la entrada de un pedido a una ruta que se registra. se guarda cuando
// el handler termina, tambien si corta una descarga a la mitad
func (s *Server) begin(r *http.Request, action string, id identity) (*http.Request, func()) {
	entry := &auditEntry{Username: id.username, IP: s.auth.clientIP(r), Action: action, Instance: r.PathValue("name")}
	r = r.WithContext(context.WithValue(r.Context(), auditKey{}, entry))
	return r, func() { s.auth.audit.add(*entry) }
}

type auditView struct {
	ID       int64     `json:"id"`
	Time     time.Time `json:"time"`
	Username string    `json:"username"`
	IP       string    `json:"ip"`
	Action   string    `json:"action"`
	Instance string    `json:"instance,omitempty"`
	Target   string    `json:"target,omitempty"`
	Detail   string    `json:"detail,omitempty"`
	Changes  []string  `json:"changes,omitempty"`
	Error    string    `json:"error,omitempty"`
}

func (s *Server) handleAudit(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	before, _ := strconv.ParseInt(query.Get("before"), 10, 64)
	filter := auditFilter{username: query.Get("user"), instance: query.Get("instance"), kind: query.Get("kind"), failed: query.Get("failed") == "1", before: before}
	// una de mas, para saber si quedan
	found, err := s.auth.audit.find(filter, auditPage+1)
	if err != nil {
		writeError(w, r, err)
		return
	}
	more := len(found) > auditPage
	found = found[:min(len(found), auditPage)]
	entries, language := make([]auditView, len(found)), languageOf(r)
	for i, each := range found {
		entries[i] = auditView{ID: each.ID, Time: each.Time, Username: each.Username, IP: each.IP, Action: each.Action, Instance: each.Instance, Target: each.Target, Detail: each.Detail, Changes: each.Changes}
		if each.Failure != nil {
			entries[i].Error = each.Failure.In(language)
		}
	}
	view := map[string]any{"entries": entries, "more": more}
	if before == 0 {
		for name, column := range map[string]string{"users": "username", "instances": "instance"} {
			if view[name], err = s.auth.audit.distinct(column); err != nil {
				writeError(w, r, err)
				return
			}
		}
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) recordLogin(r *http.Request, typed string, err error) {
	entry := auditEntry{IP: s.auth.clientIP(r), Action: "account.login"}
	s.auth.mu.Lock()
	// una que no existe no se anota: a veces es una contraseña escrita en el campo
	// de al lado
	if account := s.auth.find(typed); account != nil {
		entry.Username = account.Username
	}
	s.auth.mu.Unlock()
	if err != nil {
		var known *i18n.Error
		if !errors.As(err, &known) || (known.Code != codeInvalidCredentials && known.Code != codeSecondStepInvalid) {
			return
		}
		entry.fail(err)
	}
	s.auth.audit.add(entry)
}

func grantsText(roles accounts, grants map[string]string) string {
	var parts []string
	for name, id := range grants {
		if found := roles.role(id); found != nil {
			parts = append(parts, name+": "+found.Name)
		}
	}
	slices.Sort(parts)
	return strings.Join(parts, ", ")
}

func permissionsText(permissions []permission) string {
	names := make([]string, len(permissions))
	for i, each := range permissions {
		names[i] = string(each)
	}
	return strings.Join(names, ", ")
}

func changesText(changes map[string]string) string {
	var parts []string
	for key, value := range changes {
		if strings.Contains(key, "password") || strings.Contains(key, "secret") {
			value = "•••"
		}
		parts = append(parts, key+"="+value)
	}
	slices.Sort(parts)
	return strings.Join(parts, ", ")
}

func rulesText(changes map[string]json.RawMessage) string {
	var parts []string
	for name, value := range changes {
		parts = append(parts, strings.TrimPrefix(name, "minecraft:")+"="+string(value))
	}
	slices.Sort(parts)
	return strings.Join(parts, ", ")
}

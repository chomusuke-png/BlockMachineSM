package web

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"sync"
	"time"

	"minecraft-manager/internal/i18n"
	"minecraft-manager/internal/instance"
	"minecraft-manager/internal/logx"
	"minecraft-manager/internal/supervisor"
)

const (
	eventsKept = 30 * 24 * time.Hour
	// por servidor, para que uno con mucha gente no llene la base
	eventsMax     = 5000
	eventsPruning = 200
	eventsPage    = 50
)

type eventLog struct {
	db *sql.DB

	mu      sync.Mutex
	written map[string]int
}

func newEventLog(db *sql.DB) *eventLog {
	log := &eventLog{db: db, written: map[string]int{}}
	log.prune("", time.Now())
	return log
}

// si no se puede guardar se avisa igual a quien este mirando, con ID 0
func (l *eventLog) add(event supervisor.Event) int64 {
	params, err := json.Marshal(storable(event.Params))
	if err != nil {
		params = []byte("{}")
	}
	result, err := l.db.Exec("INSERT INTO events (time, instance, code, params, username) VALUES (?, ?, ?, ?, ?)",
		millis(event.Time), event.Instance, event.Code, string(params), event.By)
	if err != nil {
		logx.Warn("No se pudo guardar la actividad de %s: %v", event.Instance, err)
		return 0
	}
	l.mu.Lock()
	l.written[event.Instance]++
	due := l.written[event.Instance]%eventsPruning == 0
	l.mu.Unlock()
	if due {
		l.prune(event.Instance, event.Time)
	}
	id, _ := result.LastInsertId()
	return id
}

func (l *eventLog) prune(name string, now time.Time) {
	_, err := l.db.Exec("DELETE FROM events WHERE time < ?", millis(now.Add(-eventsKept)))
	if err == nil && name != "" {
		_, err = l.db.Exec("DELETE FROM events WHERE instance = ? AND id <= (SELECT id FROM events WHERE instance = ? ORDER BY id DESC LIMIT 1 OFFSET ?)", name, name, eventsMax)
	}
	if err != nil {
		logx.Warn("No se pudo limpiar la actividad guardada: %v", err)
	}
}

// forget es para que otro servidor con el mismo nombre no la herede
func (l *eventLog) forget(name string) {
	if _, err := l.db.Exec("DELETE FROM events WHERE instance = ?", name); err != nil {
		logx.Warn("No se pudo borrar la actividad de %s: %v", name, err)
	}
}

func (l *eventLog) find(name string, before int64, limit int) ([]supervisor.Event, error) {
	found := []supervisor.Event{}
	err := eachRow(l.db, "SELECT id, time, instance, code, params, username FROM events WHERE instance = ? AND (? = 0 OR id < ?) ORDER BY id DESC LIMIT ?", func(scan func(...any) error) error {
		var each supervisor.Event
		var at int64
		var params string
		if err := scan(&each.ID, &at, &each.Instance, &each.Code, &params, &each.By); err != nil {
			return err
		}
		each.Time, each.Params = fromMillis(at), readParams([]byte(params))
		found = append(found, each)
		return nil
	}, name, before, before, limit)
	return found, err
}

// storable cambia los errores por su texto: como JSON quedarian vacios
func storable(params i18n.Params) i18n.Params {
	plain := i18n.Params{}
	for name, value := range params {
		if cause, ok := value.(error); ok {
			value = cause.Error()
		}
		plain[name] = value
	}
	return plain
}

// readParams los deja para mostrarse como antes de guardarlos: un numero grande
// leido como float64 saldria con exponente, y una lista entre corchetes
func readParams(data []byte) i18n.Params {
	params := i18n.Params{}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if decoder.Decode(&params) != nil {
		return nil
	}
	for name, value := range params {
		list, ok := value.([]any)
		if !ok {
			continue
		}
		texts := make([]string, 0, len(list))
		for _, each := range list {
			if text, ok := each.(string); ok {
				texts = append(texts, text)
			}
		}
		if len(texts) == len(list) {
			params[name] = texts
		}
	}
	return params
}

func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if _, err := instance.Get(name); err != nil {
		writeError(w, r, err)
		return
	}
	before, _ := strconv.ParseInt(r.URL.Query().Get("before"), 10, 64)
	// uno de mas, para saber si quedan
	found, err := s.events.find(name, before, eventsPage+1)
	if err != nil {
		writeError(w, r, err)
		return
	}
	more := len(found) > eventsPage
	found = found[:min(len(found), eventsPage)]
	language := languageOf(r)
	views := make([]eventView, len(found))
	for i, event := range found {
		views[i] = newEventView(event, language)
	}
	writeJSON(w, http.StatusOK, map[string]any{"events": views, "more": more})
}

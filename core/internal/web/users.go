package web

import (
	"database/sql"
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"minecraft-manager/internal/i18n"
	"minecraft-manager/internal/instance"
)

// empieza con letra, numero o guion bajo para que "." y ".." no sean usuarios
var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,31}$`)

// user es una cuenta como se guarda en disco: nunca la contraseña, solo su hash
type user struct {
	id           int64
	Username     string `json:"username"`
	PasswordHash string `json:"password_hash"`
	// cambia con la contraseña, y eso cierra las sesiones abiertas con la anterior
	Epoch      string            `json:"epoch"`
	Admin      bool              `json:"admin,omitempty"`
	MustChange bool              `json:"must_change,omitempty"`
	Instances  map[string]string `json:"instances,omitempty"`
	// nil si nunca guardo ninguna
	Appearance map[string]string `json:"appearance,omitzero"`
	// la clave tiene que guardarse como es: con ella se calculan los codigos
	TOTPSecret string `json:"totp_secret,omitempty"`
	// solo los hash, porque valen por una contraseña
	RecoveryCodes []string `json:"recovery_codes,omitempty"`
}

// lo que ya esta en uso no se modifica: los cambios se hacen en copias
type accounts struct {
	Roles []*role `json:"roles"`
	Users []*user `json:"users"`
}

func hashPassword(password string) (string, error) {
	if len(password) < minPasswordLength {
		return "", i18n.NewError(codePasswordWeak, i18n.Params{"min": minPasswordLength})
	}
	if len(password) > maxPasswordBytes {
		return "", i18n.NewError(codePasswordLong, i18n.Params{"max": maxPasswordBytes})
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	return string(hash), err
}

func newUser(username, password string) (*user, error) {
	if !usernamePattern.MatchString(username) {
		return nil, i18n.NewError(codeUsernameInvalid, nil)
	}
	hash, err := hashPassword(password)
	if err != nil {
		return nil, err
	}
	account := &user{Username: username}
	account.setPassword(hash, false)
	return account, nil
}

func (u *user) setPassword(hash string, temporary bool) {
	u.PasswordHash = hash
	u.Epoch = randomToken(8)
	u.MustChange = temporary
}

func (f accounts) identity(u *user) identity {
	id := identity{username: u.Username, admin: u.Admin, mustChange: u.MustChange, instances: map[string][]permission{}}
	for name, assigned := range u.Instances {
		if found := f.role(assigned); found != nil {
			id.instances[name] = append([]permission{permView}, found.Permissions...)
		}
	}
	return id
}

func (u *user) clone() *user {
	copied := *u
	copied.Instances = maps.Clone(u.Instances)
	return &copied
}

// las primeras versiones tenian una sola cuenta, en otro archivo
func importOldest(dir string) error {
	path, legacy := filepath.Join(dir, oldUsersFile), filepath.Join(dir, "panel_auth.json")
	if _, err := os.Stat(path); !missing(err) {
		return err
	}
	data, err := os.ReadFile(legacy)
	if missing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	account := &user{Admin: true, Epoch: randomToken(8)}
	if err := json.Unmarshal(data, account); err != nil {
		return err
	}
	if account.Username == "" || account.PasswordHash == "" {
		return nil
	}
	if err := writePrivate(path, accounts{Users: []*user{account}}); err != nil {
		return err
	}
	return os.Rename(legacy, legacy+".bak")
}

// refresh vuelve a leer las cuentas si las cambio otro programa
func (a *auth) refresh(db querier) error {
	version, err := dataVersion(db)
	if err != nil || (a.loaded && version == a.version) {
		return err
	}
	found, err := readAccounts(db)
	if err != nil {
		return err
	}
	a.data, a.version, a.loaded = found, version, true
	return nil
}

func (a *auth) reload(now bool) {
	if !now && a.now().Sub(a.checked) < reloadEvery {
		return
	}
	a.checked = a.now()
	_ = a.refresh(a.db)
}

// change guarda lo que edit cambie en next, todo o nada. edit no puede consultar
// la base, que tiene una sola conexion y ya esta tomada
func (a *auth) change(edit func(next *accounts) error) error {
	var next accounts
	err := inTransaction(a.db, func(tx *sql.Tx) error {
		if err := a.refresh(tx); err != nil {
			return err
		}
		next = accounts{Roles: slices.Clone(a.data.Roles), Users: slices.Clone(a.data.Users)}
		if err := edit(&next); err != nil {
			return err
		}
		return writeAccounts(tx, a.data, next)
	})
	if err == nil {
		a.data = next
	}
	return err
}

// find busca sin distinguir mayusculas, para que no haya un "Ana" y un "ana"
func (a *auth) find(username string) *user {
	for _, account := range a.data.Users {
		if strings.EqualFold(account.Username, username) {
			return account
		}
	}
	return nil
}

func (a *auth) update(username string, change func(*user) error) (*user, error) {
	var changed *user
	err := a.change(func(next *accounts) error {
		i := slices.IndexFunc(next.Users, func(account *user) bool { return strings.EqualFold(account.Username, username) })
		if i < 0 {
			return i18n.NewError(codeUserNotFound, i18n.Params{"username": username})
		}
		changed = next.Users[i].clone()
		if err := change(changed); err != nil {
			return err
		}
		next.Users[i] = changed
		if !hasAdmin(next.Users) {
			return i18n.NewError(codeLastAdmin, nil)
		}
		return nil
	})
	return changed, err
}

func hasAdmin(users []*user) bool {
	return slices.ContainsFunc(users, func(account *user) bool { return account.Admin })
}

func (a *auth) create(account *user) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.change(func(next *accounts) error {
		if a.find(account.Username) != nil {
			return i18n.NewError(codeUserExists, i18n.Params{"username": account.Username})
		}
		var err error
		if account.Instances, err = next.validGrants(account.Instances); err != nil {
			return err
		}
		next.Users = append(next.Users, account)
		return nil
	})
}

func (a *auth) remove(username string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	err := a.change(func(next *accounts) error {
		if a.find(username) == nil {
			return i18n.NewError(codeUserNotFound, i18n.Params{"username": username})
		}
		next.Users = slices.DeleteFunc(next.Users, func(account *user) bool { return strings.EqualFold(account.Username, username) })
		if !hasAdmin(next.Users) {
			return i18n.NewError(codeLastAdmin, nil)
		}
		return nil
	})
	if err != nil {
		return err
	}
	a.saveSessions()
	return nil
}

func withoutGrants(users []*user, drop func(instance, roleID string) bool) []*user {
	users = slices.Clone(users)
	for i, account := range users {
		kept := account.clone()
		maps.DeleteFunc(kept.Instances, drop)
		if len(kept.Instances) != len(account.Instances) {
			users[i] = kept
		}
	}
	return users
}

// forgetInstance quita los roles sobre una instancia que se borro o que recien
// se crea, para que nadie herede el acceso a una anterior con el mismo nombre
func (a *auth) forgetInstance(name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.change(func(next *accounts) error {
		// en Windows la carpeta es la misma con otras mayusculas
		next.Users = withoutGrants(next.Users, func(existing, _ string) bool { return strings.EqualFold(existing, name) })
		return nil
	})
}

// openAccounts es para los comandos sueltos, que pueden correr con el panel abierto
func openAccounts(path string) (*auth, error) {
	a, err := newAuth(path)
	if err != nil {
		return nil, err
	}
	// si no, al abrir el panel volveria a mandar el archivo y se perderia el cambio
	if err := a.retireFiles(); err != nil {
		a.close()
		return nil, err
	}
	return a, nil
}

// RemoveTwoFactor es para quien perdio el celular y los codigos de respaldo
func RemoveTwoFactor(path, username string) error {
	a, err := openAccounts(path)
	if err != nil {
		return err
	}
	defer a.close()
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err = a.update(username, func(account *user) error {
		if account.TOTPSecret == "" {
			return i18n.NewError(codeTwoFactorOff, nil)
		}
		account.removeTwoFactor()
		return nil
	})
	if err == nil {
		a.audit.add(auditEntry{Action: "user.two_factor_off", Target: a.find(username).Username})
	}
	return err
}

func ResetPassword(path, username string) (string, error) {
	a, err := openAccounts(path)
	if err != nil {
		return "", err
	}
	defer a.close()
	password := randomToken(6)
	hash, err := hashPassword(password)
	if err != nil {
		return "", err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	_, err = a.update(username, func(account *user) error {
		account.setPassword(hash, true)
		return nil
	})
	if err == nil {
		a.audit.add(auditEntry{Action: "user.password", Target: a.find(username).Username})
	}
	return password, err
}

type userView struct {
	Username   string            `json:"username"`
	Admin      bool              `json:"admin"`
	MustChange bool              `json:"mustChange"`
	Instances  map[string]string `json:"instances"`
	TwoFactor  bool              `json:"twoFactor"`
}

func newUserView(account *user) userView {
	view := userView{Username: account.Username, Admin: account.Admin, MustChange: account.MustChange, Instances: maps.Clone(account.Instances), TwoFactor: account.TOTPSecret != ""}
	if view.Instances == nil {
		view.Instances = map[string]string{}
	}
	return view
}

func (f accounts) validGrants(instances map[string]string) (map[string]string, error) {
	valid := map[string]string{}
	for name, id := range instances {
		if id == "" {
			continue
		}
		if f.role(id) == nil {
			return nil, i18n.NewError(codeRoleNotFound, nil)
		}
		if _, err := instance.Get(name); err != nil {
			return nil, err
		}
		valid[name] = id
	}
	return valid, nil
}

func (s *Server) handleListUsers(w http.ResponseWriter, r *http.Request) {
	s.auth.mu.Lock()
	views := make([]userView, 0, len(s.auth.data.Users))
	for _, account := range s.auth.data.Users {
		views = append(views, newUserView(account))
	}
	s.auth.mu.Unlock()
	writeJSON(w, http.StatusOK, views)
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username  string            `json:"username"`
		Password  string            `json:"password"`
		Admin     bool              `json:"admin"`
		Instances map[string]string `json:"instances"`
	}
	if err := readJSON(w, r, &body); err != nil {
		writeError(w, r, err)
		return
	}
	audited(r).about(body.Username, "")
	audited(r).changed("admin", body.Admin)
	account, err := newUser(body.Username, body.Password)
	if err != nil {
		writeError(w, r, err)
		return
	}
	account.MustChange = true
	account.Admin = body.Admin
	if !body.Admin {
		account.Instances = body.Instances
	}
	if err := s.auth.create(account); err != nil {
		writeError(w, r, err)
		return
	}
	s.auth.mu.Lock()
	audited(r).Detail = grantsText(s.auth.data, account.Instances)
	s.auth.mu.Unlock()
	writeJSON(w, http.StatusCreated, newUserView(account))
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Admin     *bool             `json:"admin"`
		Instances map[string]string `json:"instances"`
		Password  *string           `json:"password"`
		// solo se puede quitar: activarla pide el celular de esa persona
		RemoveTwoFactor bool `json:"removeTwoFactor"`
	}
	if err := readJSON(w, r, &body); err != nil {
		writeError(w, r, err)
		return
	}
	username := r.PathValue("user")
	entry := audited(r)
	entry.about(username, "")
	entry.changed("password", body.Password != nil)
	entry.changed("twoFactorOff", body.RemoveTwoFactor)

	hash := ""
	if body.Password != nil {
		if strings.EqualFold(username, who(r).username) {
			writeError(w, r, i18n.NewError(codeOwnPassword, nil))
			return
		}
		var err error
		if hash, err = hashPassword(*body.Password); err != nil {
			writeError(w, r, err)
			return
		}
	}

	if body.RemoveTwoFactor && strings.EqualFold(username, who(r).username) {
		// si no, con una sesion robada se quitaria sin la contraseña
		writeError(w, r, i18n.NewError(codeOwnTwoFactor, nil))
		return
	}

	s.auth.mu.Lock()
	changed, err := s.auth.update(username, func(account *user) error {
		if body.RemoveTwoFactor {
			account.removeTwoFactor()
		}
		if hash != "" {
			account.setPassword(hash, true)
		}
		if body.Admin != nil {
			entry.changed("admin", *body.Admin && !account.Admin)
			entry.changed("notAdmin", !*body.Admin && account.Admin)
			account.Admin = *body.Admin
		}
		if body.Instances != nil {
			before := account.Instances
			grants, err := s.auth.data.validGrants(body.Instances)
			if err != nil {
				return err
			}
			account.Instances = grants
			entry.Detail = grantsText(s.auth.data, grants)
			entry.changed("access", !maps.Equal(before, grants))
		}
		if account.Admin {
			account.Instances = nil
		}
		return nil
	})
	s.auth.mu.Unlock()
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, newUserView(changed))
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	audited(r).about(r.PathValue("user"), "")
	if err := s.auth.remove(r.PathValue("user")); err != nil {
		writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Current string `json:"current"`
		Next    string `json:"next"`
	}
	if err := readJSON(w, r, &body); err != nil {
		writeError(w, r, err)
		return
	}
	if err := s.auth.changePassword(r, body.Current, body.Next); err != nil {
		writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

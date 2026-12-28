package web

import (
	"net/http"
	"slices"
	"strings"
	"unicode"

	"minecraft-manager/internal/i18n"
)

const maxRoleName = 32

type role struct {
	ID          string       `json:"id"`
	Name        string       `json:"name"`
	Permissions []permission `json:"permissions"`
}

func newRole(id, name string, wanted []permission) (*role, error) {
	name = strings.TrimSpace(name)
	if name == "" || len([]rune(name)) > maxRoleName || strings.ContainsFunc(name, unicode.IsControl) {
		return nil, i18n.NewError(codeRoleNameInvalid, i18n.Params{"max": maxRoleName})
	}
	chosen := map[permission]bool{}
	for _, each := range wanted {
		i := slices.IndexFunc(grantable, func(info permissionInfo) bool { return info.ID == each })
		if i < 0 {
			return nil, i18n.NewError(codePermissionInvalid, i18n.Params{"permission": string(each)})
		}
		chosen[each] = true
		if needed := grantable[i].Requires; needed != "" {
			chosen[needed] = true
		}
	}
	created := &role{ID: id, Name: name, Permissions: []permission{}}
	for _, info := range grantable {
		if chosen[info.ID] {
			created.Permissions = append(created.Permissions, info.ID)
		}
	}
	return created, nil
}

func (f accounts) role(id string) *role {
	for _, each := range f.Roles {
		if each.ID == id {
			return each
		}
	}
	return nil
}

func (a *auth) saveRole(saved *role, isNew bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.change(func(next *accounts) error {
		position := -1
		for i, each := range next.Roles {
			if each.ID == saved.ID {
				position = i
			} else if strings.EqualFold(each.Name, saved.Name) {
				return i18n.NewError(codeRoleExists, i18n.Params{"name": saved.Name})
			}
		}
		switch {
		case isNew:
			next.Roles = append(next.Roles, saved)
		case position < 0:
			return i18n.NewError(codeRoleNotFound, nil)
		default:
			next.Roles[position] = saved
		}
		return nil
	})
}

func (a *auth) removeRole(id string) (name string, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	err = a.change(func(next *accounts) error {
		found := next.role(id)
		if found == nil {
			return i18n.NewError(codeRoleNotFound, nil)
		}
		name = found.Name
		next.Roles = slices.DeleteFunc(next.Roles, func(each *role) bool { return each.ID == id })
		next.Users = withoutGrants(next.Users, func(_, assigned string) bool { return assigned == id })
		return nil
	})
	return name, err
}

type rolesView struct {
	Roles       []*role          `json:"roles"`
	Permissions []permissionInfo `json:"permissions"`
}

func (s *Server) handleListRoles(w http.ResponseWriter, r *http.Request) {
	s.auth.mu.Lock()
	view := rolesView{Roles: append([]*role{}, s.auth.data.Roles...), Permissions: grantable}
	s.auth.mu.Unlock()
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleCreateRole(w http.ResponseWriter, r *http.Request) {
	s.storeRole(w, r, randomToken(6), true)
}

func (s *Server) handleUpdateRole(w http.ResponseWriter, r *http.Request) {
	s.storeRole(w, r, r.PathValue("role"), false)
}

func (s *Server) storeRole(w http.ResponseWriter, r *http.Request, id string, isNew bool) {
	var body struct {
		Name        string       `json:"name"`
		Permissions []permission `json:"permissions"`
	}
	if err := readJSON(w, r, &body); err != nil {
		writeError(w, r, err)
		return
	}
	audited(r).about(body.Name, permissionsText(body.Permissions))
	saved, err := newRole(id, body.Name, body.Permissions)
	if err == nil {
		err = s.auth.saveRole(saved, isNew)
	}
	if err != nil {
		writeError(w, r, err)
		return
	}
	status := http.StatusOK
	if isNew {
		status = http.StatusCreated
	}
	writeJSON(w, status, saved)
}

func (s *Server) handleDeleteRole(w http.ResponseWriter, r *http.Request) {
	name, err := s.auth.removeRole(r.PathValue("role"))
	audited(r).about(name, "")
	if err != nil {
		writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

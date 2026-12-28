package api

import (
	"net/http"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
)

// Databases Beacon keeps the logins of (sshgate's databases.go): PostgreSQL, MySQL, SQL Server, MongoDB
// and Redis servers people and agents use through Beacon without holding their passwords. What was done on them is in the routes of
// the record that are there already: sessions (one for each connection), command records (each
// statement, of kind sql) and their output, the timeline and the audit log. run is the REST twin of MCP's
// run_command with a database.

func init() { Routes = append(Routes, databaseRoutes...) }

var databaseRoutes = []string{
	"GET /api/v1/databases", "POST /api/v1/databases", "GET /api/v1/databases/{name}", "PATCH /api/v1/databases/{name}",
	"DELETE /api/v1/databases/{name}", "PUT /api/v1/databases/{name}/accounts/{account}/login",
	"DELETE /api/v1/databases/{name}/accounts/{account}/login", "POST /api/v1/databases/{name}/accounts/{account}/check",
	"POST /api/v1/databases/{name}/run",
}

func (s *Server) registerDatabases(mux *http.ServeMux) {
	mux.Handle("GET /api/v1/databases", s.with("status:read|machines:ssh", s.listDatabases))
	mux.Handle("POST /api/v1/databases", s.with("machines:write", s.addDatabase))
	mux.Handle("GET /api/v1/databases/{name}", s.with("status:read|machines:ssh", s.getDatabase))
	mux.Handle("PATCH /api/v1/databases/{name}", s.with("machines:write", s.updateDatabase))
	mux.Handle("DELETE /api/v1/databases/{name}", s.with("machines:write", s.removeDatabase))
	mux.Handle("PUT /api/v1/databases/{name}/accounts/{account}/login", s.with("machines:write", s.setDatabaseLogin))
	mux.Handle("DELETE /api/v1/databases/{name}/accounts/{account}/login", s.with("machines:write", s.clearDatabaseLogin))
	mux.Handle("POST /api/v1/databases/{name}/accounts/{account}/check", s.with("machines:ssh|machines:write", s.checkDatabase))
	mux.Handle("POST /api/v1/databases/{name}/run", s.with("machines:ssh", s.runSQL))
}

func (s *Server) listDatabases(w http.ResponseWriter, _ *http.Request, who bridge.Actor) {
	list, err := s.SSH.Databases(gateActor(who))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, withNames(map[string]any{"databases": list}, s.Auth.Store.Directory(*who.As).Databases))
}

// withNames adds to the answer of a list what else an agent may ask for, when it is shown the directory (store.Directory).
func withNames(out map[string]any, names []store.Named) map[string]any {
	if len(names) > 0 {
		out["may_ask_for"] = names
	}
	return out
}

func (s *Server) getDatabase(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	v, err := s.SSH.Database(gateActor(who), r.PathValue("name"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) addDatabase(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in sshgate.DatabaseInput
	if !readJSON(w, r, &in) {
		return
	}
	v, err := s.SSH.AddDatabase(r.Context(), gateActor(who), in)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, v)
}

func (s *Server) updateDatabase(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in sshgate.DatabaseUpdate
	if !readJSON(w, r, &in) {
		return
	}
	v, err := s.SSH.UpdateDatabase(r.Context(), gateActor(who), r.PathValue("name"), in)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

func (s *Server) removeDatabase(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	if err := s.SSH.RemoveDatabase(r.Context(), gateActor(who), r.PathValue("name")); err != nil {
		s.gateError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setDatabaseLogin keeps the login Beacon signs in to a database's account with, or changes it. The
// answer is the database, which says that a login is kept and never what it is.
func (s *Server) setDatabaseLogin(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in sshgate.DatabaseLoginInput
	if !readJSON(w, r, &in) {
		return
	}
	v, err := s.SSH.SetDatabaseLogin(r.Context(), gateActor(who), r.PathValue("name"), r.PathValue("account"), in)
	if err != nil {
		s.keptLoginError(w, in.FromItem, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// clearDatabaseLogin forgets the login Beacon keeps for a database's account.
func (s *Server) clearDatabaseLogin(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	v, err := s.SSH.ClearDatabaseLogin(r.Context(), gateActor(who), r.PathValue("name"), r.PathValue("account"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// checkDatabase signs in to a database as one of its accounts with the login Beacon keeps, and says what
// it found: ready, no_login, unreachable, tls_failed, login_refused or protocol_error. Never the login.
func (s *Server) checkDatabase(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	out, err := s.SSH.CheckDatabase(r.Context(), gateActor(who), r.PathValue("name"), r.PathValue("account"))
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

// runSQL runs one statement on a database as the account the caller may use, and answers its result.
func (s *Server) runSQL(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in sshgate.SQLInput
	if !readBody(w, r, &in, 2<<20) {
		return
	}
	out, err := s.SSH.RunSQL(r.Context(), gateActor(who), r.PathValue("name"), in)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

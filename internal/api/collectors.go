package api

import (
	"net/http"
	"strconv"

	"github.com/openlinkos/beacon/internal/bridge"
	"github.com/openlinkos/beacon/internal/sshgate"
	"github.com/openlinkos/beacon/internal/store"
	"github.com/openlinkos/beacon/internal/targets"
)

// The machines' collectors: installing, upgrading and removing them over the bastion (a job, followed at
// GET /jobs/{id}), and the collection configuration with its overrides. What each collector last said is in
// the machines themselves (GET /machines, collector).

func init() { Routes = append(Routes, collectorRoutes...) }

var collectorRoutes = []string{
	"POST /api/v1/machines/collectors", "POST /api/v1/machines/{name}/collector", "DELETE /api/v1/machines/{name}/collector",
	"GET /api/v1/collection", "PUT /api/v1/collection", "DELETE /api/v1/collection", "GET /api/v1/collection/history",
	"GET /api/v1/machine-groups/{id}/collection", "PUT /api/v1/machine-groups/{id}/collection", "DELETE /api/v1/machine-groups/{id}/collection",
	"GET /api/v1/machine-groups/{id}/collection/history",
	"GET /api/v1/machines/{name}/collection", "PUT /api/v1/machines/{name}/collection", "DELETE /api/v1/machines/{name}/collection",
	"GET /api/v1/machines/{name}/collection/history",
}

func (s *Server) registerCollectors(mux *http.ServeMux) {
	const read, write = "status:read|machines:ssh", "machines:write"
	mux.Handle("POST /api/v1/machines/collectors", s.with(write, s.collectors))
	mux.Handle("POST /api/v1/machines/{name}/collector", s.with(write, s.collector(sshgate.CollectorInstall)))
	mux.Handle("DELETE /api/v1/machines/{name}/collector", s.with(write, s.collector(sshgate.CollectorRemove)))
	for _, at := range []struct{ path, scope, name string }{
		{"/api/v1/collection", store.CollectionDefault, ""},
		{"/api/v1/machine-groups/{id}/collection", store.CollectionGroup, "id"},
		{"/api/v1/machines/{name}/collection", store.CollectionMachine, "name"},
	} {
		mux.Handle("GET "+at.path, s.with(read, s.getCollection(at.scope, at.name)))
		mux.Handle("PUT "+at.path, s.with(write, s.setCollection(at.scope, at.name, true)))
		mux.Handle("DELETE "+at.path, s.with(write, s.setCollection(at.scope, at.name, false)))
		mux.Handle("GET "+at.path+"/history", s.with(read, s.collectionHistory(at.scope, at.name)))
	}
}

// collectors installs or removes the collectors of several machines: a job.
func (s *Server) collectors(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
	var in sshgate.CollectorInput
	if !readJSON(w, r, &in) {
		return
	}
	s.startCollectors(w, r, who, in)
}

// collector installs (POST) or removes (DELETE) the collector of one machine: a job of one machine. The
// account comes in the body of an installation, or as ?account=; ?forget=true removes without the machine.
func (s *Server) collector(action string) func(http.ResponseWriter, *http.Request, bridge.Actor) {
	return func(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
		in := sshgate.CollectorInput{Account: r.URL.Query().Get("account")}
		if r.Method == http.MethodPost && r.ContentLength != 0 {
			var body struct {
				Account string `json:"account"`
			}
			if !readJSON(w, r, &body) {
				return
			}
			if body.Account != "" {
				in.Account = body.Account
			}
		}
		if f := r.URL.Query().Get("forget"); f != "" {
			on, err := strconv.ParseBool(f)
			if err != nil {
				writeError(w, http.StatusBadRequest, "bad_input", "forget is true or false")
				return
			}
			in.Forget = on
		}
		if _, ok := s.SSH.Store().Machine(r.PathValue("name")); !ok {
			s.gateError(w, sshgate.ErrNoMachine)
			return
		}
		in.Action, in.Machines = action, []string{r.PathValue("name")}
		s.startCollectors(w, r, who, in)
	}
}

func (s *Server) startCollectors(w http.ResponseWriter, r *http.Request, who bridge.Actor, in sshgate.CollectorInput) {
	j, err := s.SSH.StartCollectorJob(r.Context(), gateActor(who), in)
	if err != nil {
		s.gateError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, j)
}

func (s *Server) getCollection(scope, param string) func(http.ResponseWriter, *http.Request, bridge.Actor) {
	return func(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
		v, err := s.SSH.Collection(scope, pathName(r, param))
		if err != nil {
			s.gateError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
}

// setCollection sets the collection configuration of a scope (PUT, the whole object), or removes it (DELETE).
func (s *Server) setCollection(scope, param string, put bool) func(http.ResponseWriter, *http.Request, bridge.Actor) {
	return func(w http.ResponseWriter, r *http.Request, who bridge.Actor) {
		var c *targets.Collection
		if put {
			c = &targets.Collection{}
			if !readJSON(w, r, c) {
				return
			}
		}
		v, err := s.SSH.SetCollection(r.Context(), gateActor(who), scope, pathName(r, param), c)
		if err != nil {
			s.gateError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, v)
	}
}

func (s *Server) collectionHistory(scope, param string) func(http.ResponseWriter, *http.Request, bridge.Actor) {
	return func(w http.ResponseWriter, r *http.Request, _ bridge.Actor) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		changes, err := s.SSH.CollectionHistory(scope, pathName(r, param), limit)
		if err != nil {
			s.gateError(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"changes": changes})
	}
}

func pathName(r *http.Request, param string) string {
	if param == "" {
		return ""
	}
	return r.PathValue(param)
}

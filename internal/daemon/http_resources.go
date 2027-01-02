package daemon

import (
	"net/http"

	"github.com/fm39hz/gobroom/internal/control"
)

// httpResource is a REST view of control methods. It only translates: the
// checks and side effects of a change live in the method, whichever transport
// asked for it.
type httpResource struct {
	path     string
	plural   string // envelope of a listing
	singular string // envelope of one item; empty sends it bare
	filter   string // listing query parameter
	list     string
	create   string
	update   string
	remove   string
}

var httpResources = []httpResource{
	{path: "/api/providers", plural: "providers", singular: "provider",
		list: control.ProvidersList.Name(), create: control.ProvidersCreate.Name(), update: control.ProvidersUpdate.Name(), remove: control.ProvidersDelete.Name()},
	{path: "/api/connections", plural: "connections", singular: "connection", filter: "nodeID",
		list: control.ConnectionsList.Name(), create: control.ConnectionsCreate.Name(), update: control.ConnectionsUpdate.Name(), remove: control.ConnectionsDelete.Name()},
	{path: "/api/custom-models", plural: "models",
		list: control.ModelsList.Name(), update: control.CustomModelsUpsert.Name(), remove: control.CustomModelsDelete.Name()},
}

func (d *Daemon) registerHTTPResources(mux *http.ServeMux) {
	for _, resource := range httpResources {
		// Without this the catch-all handler would answer 404 for other verbs.
		allow := "GET, PUT, DELETE"
		if resource.create != "" {
			allow = "GET, POST, PUT, DELETE"
		}
		mux.HandleFunc(resource.path, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Allow", allow)
			control.WriteHTTPResult(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed", "code": string(control.CodeInvalidRequest)})
		})
		mux.HandleFunc("GET "+resource.path, func(w http.ResponseWriter, r *http.Request) {
			params := map[string]any{}
			if value := r.URL.Query().Get(resource.filter); resource.filter != "" && value != "" {
				params[resource.filter] = value
			}
			d.serveHTTPControl(w, r, resource.list, params, http.StatusOK, resource.plural)
		})
		mux.HandleFunc("DELETE "+resource.path, func(w http.ResponseWriter, r *http.Request) {
			d.serveHTTPControl(w, r, resource.remove, map[string]any{"id": r.URL.Query().Get("id")}, http.StatusNoContent, "")
		})
		write := func(verb, method string, status int) {
			if method == "" {
				return
			}
			mux.HandleFunc(verb+" "+resource.path, func(w http.ResponseWriter, r *http.Request) {
				var params map[string]any
				if err := control.DecodeHTTPBody(w, r, control.MaxMessageBytes, &params); err != nil {
					control.WriteHTTPError(w, err)
					return
				}
				d.serveHTTPControl(w, r, method, params, status, resource.singular)
			})
		}
		write("POST", resource.create, http.StatusCreated)
		write("PUT", resource.update, http.StatusOK)
	}
}

func (d *Daemon) serveHTTPControl(w http.ResponseWriter, r *http.Request, method string, params map[string]any, status int, envelope string) {
	result, err := controlHandlers[method](d, r.Context(), IPCRequest{Method: method, Params: params})
	if err != nil {
		control.WriteHTTPError(w, err)
		return
	}
	if status == http.StatusNoContent {
		w.WriteHeader(status)
		return
	}
	if envelope != "" {
		result = map[string]any{envelope: result}
	}
	control.WriteHTTPResult(w, status, result)
}

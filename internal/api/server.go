package api

import (
	"context"
	"log/slog"
	"net/http"

	apispec "github.com/donaldgifford/lore/api"
	"github.com/donaldgifford/lore/internal/api/gen"
	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/observability"
)

// BasePath is where the API is mounted.
const BasePath = "/api/v1"

// Build identifies the running binary.
type Build struct {
	Version string
	Commit  string
	Date    string
}

// Auth is what the API asks about its callers. *auth.Service implements
// it.
type Auth interface {
	SignIn(ctx context.Context, in *auth.SignIn) (*auth.Session, error)
	Resolve(ctx context.Context, sessionID string) (*auth.Person, error)
	SignOut(ctx context.Context, sessionID string) error
}

// Options are what the API handler needs.
type Options struct {
	Build Build
	// Auth signs people in and resolves sessions. Without it only the
	// operations that need no session answer.
	Auth Auth
	// Inbox answers the inbox operations. Without it they are
	// unavailable.
	Inbox Inbox
	// Review answers the review operations. Without it they are
	// unavailable.
	Review Review
	// Threads answers the thread page's operations. Without it they are
	// unavailable.
	Threads Threads
	// Search answers search. Without it, or with it disabled, search is
	// search_disabled and getMeta says search is off.
	Search Searcher
	// Status answers the status operations. Without it every component
	// is unknown and getSyncStatus is unavailable.
	Status StatusReporter
	Logger *slog.Logger
}

// Server implements the generated strict server interface.
type Server struct {
	build   Build
	auth    Auth
	inbox   Inbox
	review  Review
	threads Threads
	search  Searcher
	status  StatusReporter
	log     *slog.Logger
}

var _ gen.StrictServerInterface = (*Server)(nil)

// NewServer returns a Server.
func NewServer(opts *Options) *Server {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Server{
		build: opts.Build, auth: opts.Auth, inbox: opts.Inbox, review: opts.Review, threads: opts.Threads,
		search: opts.Search, status: opts.Status, log: log,
	}
}

// Handler returns the API mounted under BasePath, with the OpenAPI
// document served beside it at BasePath + "/openapi.yaml".
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+BasePath+"/openapi.yaml", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/yaml")
		if _, err := w.Write(apispec.Spec); err != nil {
			return // the client went away
		}
	})
	strict := gen.NewStrictHandlerWithOptions(s, []gen.StrictMiddlewareFunc{s.authenticate}, gen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			WriteProblem(w, r, http.StatusBadRequest, CodeBadRequest, err.Error())
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			s.log.ErrorContext(r.Context(), "handler error", observability.FieldError, err, observability.FieldRequestID, requestIDFrom(r.Context()))
			WriteProblem(w, r, http.StatusInternalServerError, CodeInternal, "")
		},
	})
	gen.HandlerWithOptions(strict, gen.StdHTTPServerOptions{
		BaseURL:    BasePath,
		BaseRouter: mux,
		ErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			WriteProblem(w, r, http.StatusBadRequest, CodeBadRequest, err.Error())
		},
	})
	mux.HandleFunc(BasePath+"/", func(w http.ResponseWriter, r *http.Request) {
		WriteProblem(w, r, http.StatusNotFound, CodeNotFound, "")
	})
	return withRequestID(withBearer(observability.ServerSpans("", withAccessLog(s.log, withRecover(s.log, mux)))))
}

// GetMeta implements getMeta.
func (s *Server) GetMeta(context.Context, gen.GetMetaRequestObject) (gen.GetMetaResponseObject, error) {
	return gen.GetMeta200JSONResponse{
		Version: s.build.Version, Commit: s.build.Commit, BuiltAt: s.build.Date,
		Search: s.search != nil && s.search.Enabled(),
	}, nil
}

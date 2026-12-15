package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/donaldgifford/lore/internal/api/gen"
	"github.com/donaldgifford/lore/internal/auth"
	"github.com/donaldgifford/lore/internal/observability"
)

// publicOperations are the operations api/openapi.yaml declares with
// `security: []`: they answer without a session. Every other operation
// is refused before its handler runs. A test holds this set to the
// document.
var publicOperations = map[string]bool{
	"GetMeta":       true,
	"GetStatus":     true,
	"CreateSession": true,
	"DeleteSession": true,
}

const bearerPrefix = "Bearer "

type bearerKey struct{}

// withBearer puts the request's bearer token, if it has one, in the
// context, where the strict handlers can reach it.
func withBearer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), bearerPrefix); ok && tok != "" {
			r = r.WithContext(context.WithValue(r.Context(), bearerKey{}, tok))
		}
		next.ServeHTTP(w, r)
	})
}

func bearerFrom(ctx context.Context) string {
	tok, ok := ctx.Value(bearerKey{}).(string)
	if !ok {
		return ""
	}
	return tok
}

// authenticate is the one place a request becomes a principal. An
// operation that is not public runs only with a session, and its handler
// finds the principal in the context.
func (s *Server) authenticate(next gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
	if publicOperations[operationID] {
		return next
	}
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
		if s.auth == nil {
			WriteProblem(w, r, http.StatusUnauthorized, CodeUnauthenticated, "")
			return nil, nil
		}
		person, err := s.auth.Resolve(ctx, bearerFrom(ctx))
		if errors.Is(err, auth.ErrNoSession) {
			WriteProblem(w, r, http.StatusUnauthorized, CodeUnauthenticated, "")
			return nil, nil
		}
		if err != nil {
			status, code := s.failure(ctx, err)
			WriteProblem(w, r, status, code, "")
			return nil, nil
		}
		if id, ok := person.UserID(); ok {
			noteUser(ctx, id)
		}
		ctx = auth.WithPrincipal(ctx, person)
		return next(ctx, w, r.WithContext(ctx), request)
	}
}

// failure is the status and code an error from below a handler answers
// with. An authorisation that is gone answers as no session does, so the
// BFF sends the person back through sign-in.
func (s *Server) failure(ctx context.Context, err error) (status int, code Code) {
	switch {
	case auth.Revoked(err), errors.Is(err, auth.ErrNoSession):
		return http.StatusUnauthorized, CodeUnauthenticated
	case errors.Is(err, context.Canceled):
		return http.StatusServiceUnavailable, CodeUnavailable
	}
	// Anything else here is GitHub, the store or the sealer not
	// answering. The error is logged, never sent.
	s.log.ErrorContext(ctx, "request failed", observability.FieldError, err, observability.FieldRequestID, requestIDFrom(ctx))
	return http.StatusServiceUnavailable, CodeUnavailable
}

func me(p *auth.Person) gen.Me {
	return gen.Me{Id: p.ID, Login: p.Login(), Name: p.Name, AvatarUrl: p.AvatarURL, Admin: p.Admin()}
}

// CreateSession implements createSession.
func (s *Server) CreateSession(ctx context.Context, req gen.CreateSessionRequestObject) (gen.CreateSessionResponseObject, error) {
	fail := func(status int, code Code, detail string) (gen.CreateSessionResponseObject, error) {
		return gen.CreateSessiondefaultApplicationProblemPlusJSONResponse{
			Body: problem(ctx, status, code, detail), StatusCode: status,
		}, nil
	}
	if s.auth == nil {
		return fail(http.StatusServiceUnavailable, CodeUnavailable, "sign-in is not configured")
	}
	if req.Body == nil || req.Body.Code == "" || req.Body.CodeVerifier == "" {
		return fail(http.StatusBadRequest, CodeBadRequest, "code and code_verifier are required")
	}
	in := &auth.SignIn{Code: req.Body.Code, Verifier: req.Body.CodeVerifier, RedirectURI: req.Body.RedirectUri}
	if req.Body.UserAgent != nil {
		in.UserAgent = *req.Body.UserAgent
	}
	sess, err := s.auth.SignIn(ctx, in)
	switch {
	case errors.Is(err, auth.ErrBadCode):
		return fail(http.StatusBadRequest, CodeBadRequest, "the sign-in code was refused; start again")
	case errors.Is(err, auth.ErrNotAllowed):
		// Why is not said: the list is not the caller's to learn.
		return fail(http.StatusForbidden, CodeForbidden, "")
	case err != nil:
		status, code := s.failure(ctx, err)
		return fail(status, code, "")
	}
	noStore := "no-store"
	return gen.CreateSession201JSONResponse{
		Body:    gen.Session{SessionId: sess.ID, ExpiresAt: sess.ExpiresAt.UTC(), User: me(sess.Person)},
		Headers: gen.CreateSession201ResponseHeaders{CacheControl: &noStore},
	}, nil
}

// DeleteSession implements deleteSession.
func (s *Server) DeleteSession(ctx context.Context, _ gen.DeleteSessionRequestObject) (gen.DeleteSessionResponseObject, error) {
	if s.auth != nil {
		if err := s.auth.SignOut(ctx, bearerFrom(ctx)); err != nil {
			status, code := s.failure(ctx, err)
			return gen.DeleteSessiondefaultApplicationProblemPlusJSONResponse{
				Body: problem(ctx, status, code, ""), StatusCode: status,
			}, nil
		}
	}
	return gen.DeleteSession204Response{}, nil
}

// GetMe implements getMe.
func (s *Server) GetMe(ctx context.Context, _ gen.GetMeRequestObject) (gen.GetMeResponseObject, error) {
	fail := func(status int, code Code) (gen.GetMeResponseObject, error) {
		return gen.GetMedefaultApplicationProblemPlusJSONResponse{Body: problem(ctx, status, code, ""), StatusCode: status}, nil
	}
	p, ok := auth.FromContext(ctx)
	person, isPerson := p.(*auth.Person)
	if !ok || !isPerson {
		return fail(http.StatusUnauthorized, CodeUnauthenticated)
	}
	set, err := person.AllowedRepos(ctx)
	if err != nil {
		return fail(s.failure(ctx, err))
	}
	out := me(person)
	n := set.Len()
	out.VisibleRepositories = &n
	return gen.GetMe200JSONResponse(out), nil
}

package web_test

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"go.laravel.com/config"
	"go.laravel.com/cookie"
	"go.laravel.com/routing"
	"go.laravel.com/vite"
	"go.laravel.com/web"
	"go.laravel.com/webtest"
)

func TestErrorPagesCarryTheRequestsCSPNonce(t *testing.T) {
	const nonce = "r4nd0m-n0nce"
	withNonce := func(value string) web.Middleware {
		return web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
			return next(r.WithContext(vite.WithCSPNonce(r.Context(), value)))
		})
	}
	assertNonced := func(t *testing.T, body, want string) {
		t.Helper()
		tags := strings.Count(body, "<style") + strings.Count(body, "<script")
		nonced := strings.Count(body, `<style nonce="`+want+`">`) + strings.Count(body, `<script nonce="`+want+`">`)
		if tags == 0 || nonced != tags {
			t.Errorf("%d of %d inline tags carry the nonce:\n%s", nonced, tags, body)
		}
	}
	newKernel := func(handler web.Handler, debug bool) *web.Kernel {
		cfg := config.Default()
		cfg.App.Debug = debug

		return &web.Kernel{
			Handler: handler,
			Config:  cfg,
			Logger:  slog.New(slog.DiscardHandler),
		}
	}

	failing := web.Handler(func(*web.Request) *web.Response {
		return web.Fail(errors.New("boom"))
	})
	panicking := web.Handler(func(*web.Request) *web.Response {
		panic("boom")
	})
	missing := web.Handler(func(*web.Request) *web.Response {
		return web.Abort(http.StatusNotFound)
	})

	for _, debug := range []bool{true, false} {
		for _, handler := range []web.Handler{failing, panicking} {
			res := webtest.New(t, newKernel(handler.Through(withNonce(nonce)), debug)).
				Get("/").
				AssertStatus(http.StatusInternalServerError)
			assertNonced(t, res.Body, nonce)
		}
	}

	res := webtest.New(t, newKernel(missing.Through(withNonce(nonce)), false)).
		Get("/").
		AssertStatus(http.StatusNotFound)
	assertNonced(t, res.Body, nonce)

	escaped := webtest.New(t, newKernel(missing.Through(withNonce(`a"b`)), false)).
		Get("/").
		AssertStatus(http.StatusNotFound)
	assertNonced(t, escaped.Body, "a&#34;b")

	webtest.New(t, newKernel(missing, false)).
		Get("/").
		AssertStatus(http.StatusNotFound).
		AssertSee("<style>").
		AssertDontSee("nonce=")
}

func TestErrorsRespondFormatsAllJSONErrorsWithBodyAndPublicMessage(t *testing.T) {
	declined := &web.Error{Status: http.StatusPaymentRequired, Message: "The card was declined"}

	router := routing.New()
	router.Get("/api/ok", func(*web.Request) *web.Response {
		return web.JSON(map[string]any{"ok": true})
	})
	router.Get("/api/context", func(*web.Request) *web.Response {
		return web.Fail(fmt.Errorf("loading invoice 42 for tenant acme: %w", &web.Error{Status: http.StatusNotFound}))
	})
	router.Get("/api/limited", func(*web.Request) *web.Response {
		return web.Fail(&web.Error{
			Status: http.StatusTooManyRequests,
			Header: http.Header{"Retry-After": {"60"}},
		})
	})
	router.Post("/api/checkout", func(*web.Request) *web.Response {
		return web.Fail(declined)
	})
	router.Post("/api/invite", func(*web.Request) *web.Response {
		return web.Invalid("email", "That email is already invited.")
	})
	router.Get("/api/disk", func(*web.Request) *web.Response {
		return web.Fail(errors.New("the disk is full"))
	})
	router.Get("/api/upgrading", func(*web.Request) *web.Response {
		return web.Abortf(http.StatusServiceUnavailable, "We're upgrading. Back in a minute.")
	})
	router.Get("/api/panic", func(*web.Request) *web.Response {
		panic("secret panic detail")
	})

	handler, err := router.Handler()
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.App.Debug = false
	k := &web.Kernel{
		Handler: handler,
		Config:  cfg,
		Logger:  slog.New(slog.DiscardHandler),
		Errors: web.Errors{
			Respond: func(r *web.Request, res *web.Response, err error) *web.Response {
				if !r.ExpectsJSON() {
					return res
				}

				body := map[string]any{
					"type":   "about:blank",
					"title":  http.StatusText(res.Status),
					"status": res.Status,
					"detail": web.PublicMessage(r, err),
				}
				if invalid, ok := errors.AsType[*web.InputError](err); ok {
					body["errors"] = invalid.Fields
				}

				return res.WithBody(web.JSON(body)).WithHeader("Content-Type", "application/problem+json")
			},
		},
	}
	c := webtest.New(t, k)

	c.GetJSON("/api/context").
		AssertNotFound().
		AssertHeader("Content-Type", "application/problem+json").
		AssertExactJSON(map[string]any{
			"type":   "about:blank",
			"title":  "Not Found",
			"status": 404,
			"detail": "Not Found",
		})

	c.GetJSON("/api/limited").
		AssertStatus(http.StatusTooManyRequests).
		AssertHeader("Retry-After", "60").
		AssertHeader("Content-Type", "application/problem+json").
		AssertExactJSON(map[string]any{
			"type":   "about:blank",
			"title":  "Too Many Requests",
			"status": 429,
			"detail": "Too Many Requests",
		})

	c.PostJSON("/api/checkout", nil).
		AssertStatus(http.StatusPaymentRequired).
		AssertError(declined).
		AssertHeader("Content-Type", "application/problem+json").
		AssertExactJSON(map[string]any{
			"type":   "about:blank",
			"title":  "Payment Required",
			"status": 402,
			"detail": "The card was declined",
		})

	c.PostJSON("/api/invite", nil).
		AssertStatus(http.StatusUnprocessableEntity).
		AssertHeader("Content-Type", "application/problem+json").
		AssertExactJSON(map[string]any{
			"type":   "about:blank",
			"title":  "Unprocessable Entity",
			"status": 422,
			"detail": "That email is already invited.",
			"errors": map[string]any{
				"email": []string{"That email is already invited."},
			},
		})

	c.GetJSON("/api/disk").
		AssertStatus(http.StatusInternalServerError).
		AssertHeader("Content-Type", "application/problem+json").
		AssertExactJSON(map[string]any{
			"type":   "about:blank",
			"title":  "Internal Server Error",
			"status": 500,
			"detail": "Server Error",
		})

	c.GetJSON("/api/upgrading").
		AssertStatus(http.StatusServiceUnavailable).
		AssertHeader("Content-Type", "application/problem+json").
		AssertExactJSON(map[string]any{
			"type":   "about:blank",
			"title":  "Service Unavailable",
			"status": 503,
			"detail": "We're upgrading. Back in a minute.",
		})

	c.GetJSON("/api/panic").
		AssertStatus(http.StatusInternalServerError).
		AssertHeader("Content-Type", "application/problem+json").
		AssertExactJSON(map[string]any{
			"type":   "about:blank",
			"title":  "Internal Server Error",
			"status": 500,
			"detail": "Server Error",
		})

	c.GetJSON("/api/no-such-route").
		AssertNotFound().
		AssertHeader("Content-Type", "application/problem+json").
		AssertExactJSON(map[string]any{
			"type":   "about:blank",
			"title":  "Not Found",
			"status": 404,
			"detail": "Not Found",
		})

	c.PostJSON("/api/ok", nil).
		AssertStatus(http.StatusMethodNotAllowed).
		AssertHeader("Content-Type", "application/problem+json").
		AssertExactJSON(map[string]any{
			"type":   "about:blank",
			"title":  "Method Not Allowed",
			"status": 405,
			"detail": "Method Not Allowed",
		})

	c.Get("/api/context").
		AssertNotFound().
		AssertHeader("Content-Type", "text/html; charset=utf-8")
}

func TestResponseWithBodyAndCauseInMiddleware(t *testing.T) {
	problemJSON := web.MiddlewareFunc(func(r *web.Request, next web.Next) *web.Response {
		res := next(r)
		cause := res.Cause()
		if cause == nil {
			return res
		}

		body := map[string]any{
			"status": res.Status,
			"detail": web.PublicMessage(r, cause),
		}
		if invalid, ok := errors.AsType[*web.InputError](cause); ok {
			body["errors"] = invalid.Fields
		}

		return res.WithBody(web.JSON(body)).WithHeader("Content-Type", "application/problem+json")
	})

	router := routing.New()
	router.Middleware(problemJSON).Group(func(route *routing.Router) {
		route.Get("/ok", func(*web.Request) *web.Response {
			return web.JSON(map[string]any{"ok": true})
		})
		route.Get("/manual-404", func(*web.Request) *web.Response {
			return web.JSON(map[string]any{"custom": true}).WithStatus(http.StatusNotFound)
		})
		route.Get("/limited", func(*web.Request) *web.Response {
			return web.Fail(&web.Error{
				Status: http.StatusTooManyRequests,
				Header: http.Header{"Retry-After": {"30"}},
			})
		})
		route.Post("/invite", func(*web.Request) *web.Response {
			return web.Invalid("email", "That email is already invited.")
		})
		route.Get("/disk", func(*web.Request) *web.Response {
			return web.Fail(errors.New("the disk is full"))
		})
	})

	handler, err := router.Handler()
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.App.Debug = false
	k := &web.Kernel{
		Handler: handler,
		Config:  cfg,
		Logger:  slog.New(slog.DiscardHandler),
	}
	c := webtest.New(t, k)

	c.GetJSON("/ok").
		AssertStatus(http.StatusOK).
		AssertHeader("Content-Type", "application/json").
		AssertExactJSON(map[string]any{"ok": true})

	c.GetJSON("/manual-404").
		AssertNotFound().
		AssertHeader("Content-Type", "application/json").
		AssertExactJSON(map[string]any{"custom": true})

	c.GetJSON("/limited").
		AssertStatus(http.StatusTooManyRequests).
		AssertHeader("Retry-After", "30").
		AssertHeader("Content-Type", "application/problem+json").
		AssertExactJSON(map[string]any{
			"status": 429,
			"detail": "Too Many Requests",
		})

	c.PostJSON("/invite", nil).
		AssertStatus(http.StatusUnprocessableEntity).
		AssertHeader("Content-Type", "application/problem+json").
		AssertExactJSON(map[string]any{
			"status": 422,
			"detail": "That email is already invited.",
			"errors": map[string]any{
				"email": []string{"That email is already invited."},
			},
		})

	c.GetJSON("/disk").
		AssertStatus(http.StatusInternalServerError).
		AssertHeader("Content-Type", "application/problem+json").
		AssertExactJSON(map[string]any{
			"status": 500,
			"detail": "Server Error",
		})
}

func TestResponseWithBodyHeadersErrorsAndNil(t *testing.T) {
	router := routing.New()
	router.Get("/replaced", func(*web.Request) *web.Response {
		return web.Text("original").
			WithStatus(http.StatusTeapot).
			WithHeader("X-Keep", "yes").
			WithHeader("ETag", `"stale"`).
			WithHeader("Content-Encoding", "gzip").
			WithCookie(cookie.Forever("theme", "dark")).
			WithBody(web.JSON(map[string]any{"replaced": true}))
	})
	router.Get("/bad-body", func(*web.Request) *web.Response {
		return web.Text("original").
			WithStatus(http.StatusNotFound).
			WithBody(web.JSON(make(chan int)))
	})
	router.Get("/failed-first", func(*web.Request) *web.Response {
		return web.JSON(make(chan int)).WithBody(web.JSON(map[string]any{"ok": true}))
	})
	router.Get("/nil-body", func(*web.Request) *web.Response {
		return web.Text("original").
			WithStatus(http.StatusAccepted).
			WithHeader("X-Keep", "yes").
			WithHeader("ETag", `"stale"`).
			WithBody(nil)
	})
	router.Get("/fallback-respond", func(*web.Request) *web.Response {
		return web.Abort(http.StatusNotFound)
	})

	handler, err := router.Handler()
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.Default()
	cfg.App.Debug = false
	k := &web.Kernel{
		Handler: handler,
		Config:  cfg,
		Logger:  slog.New(slog.DiscardHandler),
		Errors: web.Errors{
			Respond: func(r *web.Request, res *web.Response, _ error) *web.Response {
				if r.URL.Path == "/fallback-respond" {
					return res.WithBody(web.JSON(make(chan int)))
				}

				return res
			},
		},
	}
	c := webtest.New(t, k)

	c.GetJSON("/replaced").
		AssertStatus(http.StatusTeapot).
		AssertHeader("X-Keep", "yes").
		AssertHeader("Content-Type", "application/json").
		AssertHeaderMissing("ETag").
		AssertHeaderMissing("Content-Encoding").
		AssertCookie("theme", "dark").
		AssertExactJSON(map[string]any{"replaced": true})

	c.GetJSON("/bad-body").AssertStatus(http.StatusInternalServerError)

	c.GetJSON("/failed-first").AssertStatus(http.StatusInternalServerError)

	nilRes := c.GetJSON("/nil-body").
		AssertStatus(http.StatusAccepted).
		AssertHeader("X-Keep", "yes").
		AssertHeaderMissing("Content-Type").
		AssertHeaderMissing("ETag")
	if nilRes.Body != "" {
		t.Fatalf("expected empty body, got %q", nilRes.Body)
	}

	// If Errors.Respond fails while replacing the body, the original rendered
	// error response stays intact instead of being corrupted.
	c.GetJSON("/fallback-respond").
		AssertNotFound().
		AssertHeader("Content-Type", "application/json").
		AssertExactJSON(map[string]any{"message": "Not Found"})
}

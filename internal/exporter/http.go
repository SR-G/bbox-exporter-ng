package exporter

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"html/template"
	"net/http"
	"strings"

	"github.com/labstack/echo/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"github.com/rs/zerolog"
)

type HTTPConfig struct {
	MetricsPath string
	JSONPath    string
	AuthToken   string
}

type HTTPServer struct {
	poller       *Poller
	store        *Store
	metrics      http.Handler
	metricsPath  string
	jsonPath     string
	authToken    string
	logger       zerolog.Logger
	rootTemplate *template.Template
}

func NewHTTPServer(poller *Poller, store *Store, registry *prometheus.Registry, config HTTPConfig, logger zerolog.Logger) *HTTPServer {
	return &HTTPServer{
		poller:      poller,
		store:       store,
		metrics:     promhttp.HandlerFor(registry, promhttp.HandlerOpts{ErrorHandling: promhttp.HTTPErrorOnError}),
		metricsPath: config.MetricsPath,
		jsonPath:    config.JSONPath,
		authToken:   config.AuthToken,
		logger:      logger,
		rootTemplate: template.Must(template.New("index").Parse(`<!doctype html>
<html><head><title>Bbox Exporter</title></head><body>
<h1>Bbox Exporter</h1>
<ul><li><a href="{{.Metrics}}">Prometheus metrics</a></li><li><a href="{{.JSON}}">JSON snapshot</a></li><li><a href="{{.JSON}}?view=summary">JSON summary</a></li></ul>
</body></html>`)),
	}
}

func (s *HTTPServer) Handler() *echo.Echo {
	server := echo.New()
	if s.authToken != "" {
		server.Use(func(next echo.HandlerFunc) echo.HandlerFunc {
			return func(c *echo.Context) error {
				if c.Request().URL.Path == "/readyz" {
					return next(c)
				}
				headers := c.Request().Header.Values(echo.HeaderAuthorization)
				if len(headers) == 1 {
					parts := strings.Fields(headers[0])
					if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") &&
						subtle.ConstantTimeCompare([]byte(parts[1]), []byte(s.authToken)) == 1 {
						return next(c)
					}
				}
				c.Response().Header().Set(echo.HeaderWWWAuthenticate, "Bearer")
				return c.String(http.StatusUnauthorized, "unauthorized\n")
			}
		})
	}
	server.GET(s.metricsPath, s.metricsHandler)
	server.HEAD(s.metricsPath, s.metricsHandler)
	server.GET(s.jsonPath, s.jsonHandler)
	server.HEAD(s.jsonPath, s.jsonHandler)
	server.GET("/readyz", func(c *echo.Context) error {
		return c.String(http.StatusOK, "ok\n")
	})
	server.HEAD("/readyz", func(c *echo.Context) error {
		return c.NoContent(http.StatusOK)
	})
	server.GET("/-/healthy", func(c *echo.Context) error {
		return c.String(http.StatusOK, "ok\n")
	})
	server.HEAD("/-/healthy", func(c *echo.Context) error {
		return c.NoContent(http.StatusOK)
	})
	server.GET("/-/ready", func(c *echo.Context) error {
		if !s.store.HasSnapshot() {
			return c.String(http.StatusServiceUnavailable, "no Bbox capture has completed\n")
		}
		return c.String(http.StatusOK, "ok\n")
	})
	server.HEAD("/-/ready", func(c *echo.Context) error {
		if !s.store.HasSnapshot() {
			return c.NoContent(http.StatusServiceUnavailable)
		}
		return c.NoContent(http.StatusOK)
	})
	server.GET("/", s.indexHandler)
	server.HEAD("/", func(c *echo.Context) error {
		return c.NoContent(http.StatusOK)
	})
	return server
}

func (s *HTTPServer) metricsHandler(c *echo.Context) error {
	if _, err := s.poller.request(c.Request().Context()); err != nil {
		return captureHTTPError(c, err, s.logger)
	}
	s.metrics.ServeHTTP(c.Response(), c.Request())
	return nil
}

func (s *HTTPServer) jsonHandler(c *echo.Context) error {
	snapshot, err := s.poller.request(c.Request().Context())
	if err != nil {
		return captureHTTPError(c, err, s.logger)
	}
	c.Response().Header().Set("Cache-Control", "no-store")
	if c.Request().Method == http.MethodHead {
		return c.NoContent(http.StatusOK)
	}
	if c.Request().URL.Query().Get("view") == "summary" {
		return c.JSON(http.StatusOK, summarize(snapshot))
	}
	return c.JSON(http.StatusOK, snapshot)
}

func (s *HTTPServer) indexHandler(c *echo.Context) error {
	var content bytes.Buffer
	if err := s.rootTemplate.Execute(&content, struct {
		Metrics string
		JSON    string
	}{Metrics: s.metricsPath, JSON: s.jsonPath}); err != nil {
		s.logger.Error().Err(err).Msg("render index page")
		return c.String(http.StatusInternalServerError, "could not render index page\n")
	}
	return c.HTML(http.StatusOK, content.String())
}

func captureHTTPError(c *echo.Context, err error, logger zerolog.Logger) error {
	if errors.Is(err, context.Canceled) {
		return c.String(http.StatusRequestTimeout, "request cancelled before a Bbox capture completed\n")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return c.String(http.StatusGatewayTimeout, "request timed out before a Bbox capture completed\n")
	}
	logger.Error().Err(err).Msg("wait for Bbox capture")
	return c.String(http.StatusServiceUnavailable, "Bbox capture is unavailable\n")
}

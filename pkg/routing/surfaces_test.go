package routing

import (
	"io"
	"net/http"
	"testing"

	"github.com/gofiber/fiber/v3"
)

func TestNewSurfacesMountsEachPrefixAndMiddleware(t *testing.T) {
	app := fiber.New()
	s := NewSurfaces(Config{
		App:           app,
		PublicGroup:   "/api/v1",
		JWTGroup:      "/api/v1",
		WebhookGroup:  "/webhook/v1",
		JWTMiddleware: func(c fiber.Ctx) error { return c.Next() },
	})

	s.Public.Get("/public", func(c fiber.Ctx) error { return c.SendString("public") })
	s.JWT.Get("/jwt", func(c fiber.Ctx) error { return c.SendString("jwt") })
	s.Webhooks.Post("/hook", func(c fiber.Ctx) error { return c.SendString("hook") })

	tests := []struct {
		method string
		path   string
		want   string
	}{
		{http.MethodGet, "/api/v1/public", "public"},
		{http.MethodGet, "/api/v1/jwt", "jwt"},
		{http.MethodPost, "/webhook/v1/hook", "hook"},
	}

	for _, tt := range tests {
		req, err := http.NewRequest(tt.method, tt.path, nil)
		if err != nil {
			t.Fatalf("build request: %v", err)
		}
		resp, err := app.Test(req)
		if err != nil {
			t.Fatalf("%s %s: %v", tt.method, tt.path, err)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("read body: %v", err)
		}
		_ = resp.Body.Close()
		if got := string(body); got != tt.want {
			t.Fatalf("%s %s = %q, want %q", tt.method, tt.path, got, tt.want)
		}
	}

	req, _ := http.NewRequest(http.MethodGet, "/not-mounted", nil)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != fiber.StatusNotFound {
		t.Fatalf("unmounted path status = %d, want %d", resp.StatusCode, fiber.StatusNotFound)
	}
}

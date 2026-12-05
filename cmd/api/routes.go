package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/cors"
	"github.com/gofiber/fiber/v3/middleware/recover"
	"github.com/profause/kupapaybot/internal/corewebhook"
	"github.com/profause/kupapaybot/internal/mcpserver"
	"github.com/profause/kupapaybot/internal/whatsapp"
	"github.com/profause/kupapaybot/pkg/apiresponse"
	"github.com/profause/kupapaybot/pkg/config"
	"github.com/profause/kupapaybot/pkg/logger"
	"github.com/profause/kupapaybot/pkg/ratelimit"
	"github.com/profause/kupapaybot/pkg/routing"
	"go.uber.org/fx"
)

func registerRoutes(
	cfg *config.Config,
	log *logger.Logger,
	rateLimiter *ratelimit.Middleware,
	waHandler *whatsapp.Handler,
	mcpHandler *mcpserver.Handler,
	coreHandler *corewebhook.Handler,
) *fiber.App {
	app := fiber.New(fiber.Config{
		AppName:            cfg.App.Name,
		ProxyHeader:        fiber.HeaderXForwardedFor,
		TrustProxy:         true,
		EnableIPValidation: true,
		TrustProxyConfig: fiber.TrustProxyConfig{
			Loopback:  true,
			Private:   true,
			LinkLocal: true,
		},
	})

	app.Use(recover.New())
	app.Use(logger.RequestIDMiddleware(log))
	app.Use(logger.LoggingMiddleware(log, "/health"))
	app.Use(cors.New())

	if policy, ok := buildGlobalRateLimitPolicy(cfg.RateLimit); ok {
		app.Use(rateLimiter.Limit(policy))
	}

	app.Get("/health", healthCheck)

	surfaces := routing.NewSurfaces(routing.Config{
		App:          app,
		PublicGroup:  "/api/v1",
		WebhookGroup: "/webhook/v1",
	})

	mountables := []routing.Mountable{
		waHandler,
		mcpHandler,
		coreHandler,
	}
	for _, m := range mountables {
		m.Mount(surfaces)
	}

	return app
}

func startServer(lc fx.Lifecycle, app *fiber.App, cfg *config.Config, shutdowner fx.Shutdowner) {
	stopping := make(chan struct{})

	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			go func() {
				addr := fmt.Sprintf("%s:%d", cfg.App.Host, cfg.App.Port)
				if err := app.Listen(addr, fiber.ListenConfig{DisableStartupMessage: true}); err != nil {
					select {
					case <-stopping:
						// shutdown requested
					default:
						_ = shutdowner.Shutdown()
					}
					fmt.Println("failed to start server:", err)
				}
			}()
			return nil
		},
		OnStop: func(context.Context) error {
			close(stopping)
			return app.Shutdown()
		},
	})
}

// healthCheck returns the service health status.
// @Summary Check API health
// @Tags Infrastructure
// @Produce json
// @Success 200 {object} apiresponse.SuccessDoc
// @Router /health [get]
func healthCheck(c fiber.Ctx) error {
	return apiresponse.Success(c, fiber.StatusOK, fiber.Map{"status": "ok"}, "")
}

func buildGlobalRateLimitPolicy(cfg config.RateLimitConfig) (ratelimit.Policy, bool) {
	if !cfg.Enabled || cfg.GlobalRate <= 0 {
		return ratelimit.Policy{}, false
	}
	period, err := time.ParseDuration(strings.TrimSpace(cfg.GlobalPeriod))
	if err != nil || period <= 0 {
		period = time.Minute
	}
	return ratelimit.Policy{
		Name: "global",
		Limit: ratelimit.Limit{
			Rate:   cfg.GlobalRate,
			Burst:  cfg.GlobalRate,
			Period: period,
		},
		Key: ratelimit.KeyByIP(),
	}, true
}

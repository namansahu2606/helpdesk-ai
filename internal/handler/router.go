package handler

import (
	"time"

	"github.com/gin-gonic/gin"
	"github.com/namansahu2606/helpdesk-ai/internal/middleware"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"github.com/namansahu2606/helpdesk-ai/internal/service"
	"go.uber.org/zap"
)

// RouterConfig holds everything the router needs. main.go builds the real
// services; tests build them on top of in-memory fakes.
type RouterConfig struct {
	Auth    *service.AuthService
	Users   *service.UserService
	Tickets *service.TicketService
	KB      *service.KBService
	Drafts  *service.DraftService
	Stats   *service.StatsService
	Logger  *zap.Logger

	Health HealthChecks
	// CORSOrigins lists browser origins allowed to call the API; empty
	// means no cross-origin browser access.
	CORSOrigins []string
	// RateLimit is requests per minute per client IP for the whole API,
	// and AuthRateLimit a stricter limit for login, register and refresh
	// (password guessing). Zero disables a limit; tests rely on that.
	RateLimit     int
	AuthRateLimit int
}

// NewRouter builds the Gin engine with all middleware and routes. Tests use
// it too, so they exercise exactly the routes and middleware order that
// production uses.
func NewRouter(cfg RouterConfig) *gin.Engine {
	useJSONFieldNames()

	log := cfg.Logger
	if log == nil {
		log = zap.NewNop()
	}

	authH := NewAuthHandler(cfg.Auth, cfg.Users)
	adminH := NewAdminHandler(cfg.Users)
	ticketH := NewTicketHandler(cfg.Tickets)
	kbH := NewKBHandler(cfg.KB)
	draftH := NewDraftHandler(cfg.Drafts)
	statsH := NewStatsHandler(cfg.Stats)

	r := gin.New()
	// Do not trust X-Forwarded-For from anyone: otherwise a client could
	// pick its own "IP" and walk around the rate limits. Behind a real
	// proxy, list that proxy with SetTrustedProxies instead.
	_ = r.SetTrustedProxies(nil)

	// Order matters: RequestID first so every later log line has the ID,
	// then the request logger, then recovery and error rendering, so even
	// rate-limit and CORS rejections are logged with an ID and use the
	// standard error body.
	r.Use(middleware.RequestID(), middleware.RequestLogger(log, "/healthz", "/readyz"),
		middleware.Recovery(log), middleware.ErrorHandler(log), middleware.SecurityHeaders())
	if len(cfg.CORSOrigins) > 0 {
		r.Use(middleware.CORS(cfg.CORSOrigins))
	}

	// Probes stay outside the rate limits: an orchestrator polls them
	// constantly and must never be throttled.
	r.GET("/healthz", Healthz)
	r.GET("/readyz", Readyz(cfg.Health))

	v1 := r.Group("/api/v1")
	if cfg.RateLimit > 0 {
		v1.Use(middleware.NewRateLimiter(cfg.RateLimit, time.Minute).Middleware())
	}
	authLimit := func(c *gin.Context) { c.Next() }
	if cfg.AuthRateLimit > 0 {
		authLimit = middleware.NewRateLimiter(cfg.AuthRateLimit, time.Minute).Middleware()
	}
	v1.POST("/auth/register", authLimit, authH.Register)
	v1.POST("/auth/login", authLimit, authH.Login)
	v1.POST("/auth/refresh", authLimit, authH.Refresh)
	v1.POST("/auth/logout", authH.Logout)

	authed := v1.Group("", middleware.Auth(cfg.Auth))
	authed.GET("/auth/me", authH.Me)

	// Ticket routes are open to every logged-in role; the service decides
	// what each role may see and do (customers: own tickets only).
	authed.POST("/tickets", ticketH.Create)
	authed.GET("/tickets", ticketH.List)
	authed.GET("/tickets/:id", ticketH.Get)
	authed.PATCH("/tickets/:id", ticketH.Update)
	authed.POST("/tickets/:id/messages", ticketH.Reply)

	// AI draft review. Customers get 403 from the service, even for their
	// own tickets: drafts are internal until a staff member approves one.
	authed.GET("/tickets/:id/ai-draft", draftH.Get)
	authed.POST("/tickets/:id/ai-draft/approve", draftH.Approve)
	authed.POST("/tickets/:id/ai-draft/reject", draftH.Reject)
	authed.POST("/tickets/:id/triage", draftH.Rerun)

	// Knowledge base: staff and admins read, the service lets only admins
	// write. Customers are turned away here.
	kb := authed.Group("/kb", middleware.RequireRole(model.RoleStaff, model.RoleAdmin))
	kb.GET("", kbH.List)
	kb.GET("/:id", kbH.Get)
	kb.POST("", kbH.Create)
	kb.PUT("/:id", kbH.Update)
	kb.DELETE("/:id", kbH.Delete)

	admin := authed.Group("/admin", middleware.RequireRole(model.RoleAdmin))
	admin.GET("/users", adminH.ListUsers)
	admin.PATCH("/users/:id/role", adminH.ChangeRole)
	admin.GET("/stats", statsH.Get)

	return r
}

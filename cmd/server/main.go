package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"unwise-backend/config"
	"unwise-backend/database"
	"unwise-backend/handlers"
	authmiddleware "unwise-backend/middleware"
	"unwise-backend/repository"
	"unwise-backend/services"
	"unwise-backend/storage"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/go-chi/httprate"
	"go.uber.org/zap"
)

func main() {
	logger, _ := zap.NewProduction()
	if os.Getenv("APP_ENV") == "development" {
		logger, _ = zap.NewDevelopment()
	}
	defer logger.Sync()
	undo := zap.ReplaceGlobals(logger)
	defer undo()

	cfg, err := config.Load()
	if err != nil {
		logger.Fatal("Failed to load config", zap.Error(err))
	}

	db, err := database.New(cfg.DatabaseURL)
	if err != nil {
		logger.Fatal("Failed to connect to database", zap.Error(err))
	}
	defer db.Close()

	userRepo := repository.NewUserRepository(db)
	groupRepo := repository.NewGroupRepository(db)
	expenseRepo := repository.NewExpenseRepository(db)
	friendRepo := repository.NewFriendRepository(db)
	commentRepo := repository.NewCommentRepository(db)
	currencyRepo := repository.NewCurrencyRepository(db)

	settlementService := services.NewSettlementService(expenseRepo, groupRepo)
	rateService := services.NewRateService()
	groupService := services.NewGroupService(groupRepo, userRepo, expenseRepo, settlementService, rateService, db)
	expenseService := services.NewExpenseService(expenseRepo, groupRepo, db)
	userService := services.NewUserService(userRepo, expenseRepo, db, cfg.SupabaseURL, cfg.SupabaseServiceRoleKey)
	dashboardService := services.NewDashboardService(userRepo, groupRepo, expenseRepo, userService)
	friendService := services.NewFriendService(friendRepo, userRepo, groupRepo, expenseRepo, settlementService)
	commentService := services.NewCommentService(commentRepo, expenseRepo, groupRepo)

	gemini, err := services.NewGemini(cfg.GeminiAPIKey)
	if err != nil {
		logger.Fatal("Failed to create Gemini client", zap.Error(err))
	}
	explanationService := services.NewExplanationService(gemini, expenseRepo, groupRepo, userRepo)
	receiptService := services.NewReceiptService(gemini)
	teaHandlers := handlers.NewTeaHandlers(services.NewTeaService(expenseRepo, groupRepo, gemini))

	wrappedHandlers := handlers.NewWrappedHandlers(services.NewWrappedService(expenseRepo, groupRepo, rateService))

	categoryHandlers := handlers.NewCategoryHandlers(services.NewCategoryService(repository.NewCategoryRepository(db), expenseRepo, groupRepo, rateService, gemini))

	budgetHandlers := handlers.NewBudgetHandlers(services.NewBudgetService(expenseRepo, groupRepo, rateService))

	linkService := services.NewLinkService(repository.NewLinkRepository(db), groupRepo, userRepo, expenseRepo, friendRepo, userService, db)
	linkHandlers := handlers.NewLinkHandlers(linkService)
	tabHandlers := handlers.NewTabHandlers(services.NewTabService(repository.NewTabRepository(db), groupRepo, linkService, gemini))

	storageService := storage.NewSupabaseStorage(cfg.SupabaseStorageURL, cfg.SupabaseURL, cfg.SupabaseServiceRoleKey)

	memoryHandlers := handlers.NewMemoryHandlers(services.NewMemoryService(repository.NewMemoryRepository(db), expenseRepo, groupRepo, storageService, cfg.SupabaseMemoriesBucket, cfg.SupabaseStorageBucket))

	ticketHandlers := handlers.NewTicketHandlers(services.NewTicketService(repository.NewTicketRepository(db), groupRepo, storageService, cfg.SupabaseTicketsBucket))

	recurringHandlers := handlers.NewRecurringHandlers(services.NewRecurringService(repository.NewRecurringRepository(db), expenseRepo, groupRepo, db), linkService.GroupByCode)

	authMiddleware := authmiddleware.NewAuthMiddleware(cfg.SupabaseJWTSecret, cfg.SupabaseURL)

	h := handlers.NewHandlers(
		groupService,
		expenseService,
		settlementService,
		receiptService,
		dashboardService,
		userService,
		explanationService,
		friendService,
		commentService,
		storageService,
		cfg.SupabaseStorageBucket,
		cfg.SupabaseGroupPhotosBucket,
		cfg.SupabaseUserAvatarsBucket,
	)

	importService := services.NewImportService(groupRepo, userRepo, expenseRepo, db)
	importHandlers := handlers.NewImportHandlers(importService)
	currencyHandlers := handlers.NewCurrencyHandlers(currencyRepo)

	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(authmiddleware.ClientIP)
	r.Use(authmiddleware.ZapLogger(logger))
	r.Use(middleware.Recoverer)
	r.Use(middleware.Timeout(60 * time.Second))
	// Cloud Run does not do this by itself, and a list of bills gets twelve times smaller.
	r.Use(middleware.Compress(5, "application/json", "text/csv"))
	r.Use(authmiddleware.SecurityHeaders)
	r.Use(authmiddleware.MaxBodySize(cfg.MaxBodySize))
	if cfg.Env == "production" {
		r.Use(authmiddleware.StrictTransportSecurity)
	}

	corsOptions := cors.Options{
		AllowedOrigins:   cfg.AllowedOrigins,
		AllowedMethods:   []string{"GET", "POST", "PUT", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Accept", "Authorization", "Content-Type", "X-CSRF-Token"},
		ExposedHeaders:   []string{"Link"},
		AllowCredentials: true,
		MaxAge:           300,
	}
	r.Use(cors.Handler(corsOptions))
	r.Use(authmiddleware.OldSiteMoved)

	r.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("OK"))
	})

	r.Route("/api/public", func(r chi.Router) {
		r.Group(func(r chi.Router) {
			r.Use(httprate.LimitByIP(services.PublicRateLimit, 1*time.Minute))
			linkHandlers.RegisterPublicRoutes(r, recurringHandlers.AddDue)
		})
		r.Group(func(r chi.Router) {
			r.Use(httprate.LimitByIP(services.TabRateLimit, 1*time.Minute))
			tabHandlers.RegisterPublicRoutes(r)
		})
	})

	r.Route("/api", func(r chi.Router) {
		r.Use(authMiddleware.Authenticate)
		r.Use(limitByUser(services.GeneralRateLimit))
		r.Group(func(r chi.Router) {
			r.Use(limitByUser(services.AIRateLimit))
			r.Post("/scan-receipt", h.ScanReceipt)
			r.Post("/groups/{groupID}/assign-items", h.AssignItems)
			r.Post("/expenses/explain", h.ExplainTransaction)
			r.Post("/groups/{groupID}/roast", teaHandlers.Roast)
			tabHandlers.RegisterAIRoutes(r)
		})

		r.Get("/groups/{groupID}/awards", teaHandlers.GetAwards)
		r.Get("/groups/{groupID}/wrapped", wrappedHandlers.Get)
		r.Post("/groups/{groupID}/wrapped", wrappedHandlers.AnswerTrip)
		r.Post("/groups/{groupID}/wrapped/show", wrappedHandlers.Show)
		h.RegisterRoutes(r, recurringHandlers.AddDue)
		importHandlers.RegisterRoutes(r)
		linkHandlers.RegisterRoutes(r)
		tabHandlers.RegisterRoutes(r)
		budgetHandlers.RegisterRoutes(r.With(recurringHandlers.AddDue))
		memoryHandlers.RegisterRoutes(r)
		ticketHandlers.RegisterRoutes(r)
		categoryHandlers.RegisterRoutes(r, recurringHandlers.AddDue)
		recurringHandlers.RegisterRoutes(r)
		r.Get("/currencies", currencyHandlers.GetCurrencies)
	})

	srv := &http.Server{
		Addr:    ":" + cfg.Port,
		Handler: r,
	}

	go func() {
		logger.Info("Server starting", zap.String("port", cfg.Port))
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Fatal("Server failed to start", zap.Error(err))
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info("Shutting down server...")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	if err := srv.Shutdown(ctx); err != nil {
		logger.Fatal("Server forced to shutdown", zap.Error(err))
	}

	logger.Info("Server exited")
}

// limitByUser does not count addresses: everyone at a table shares one.
func limitByUser(perMinute int) func(http.Handler) http.Handler {
	return httprate.Limit(perMinute, time.Minute, httprate.WithKeyFuncs(func(r *http.Request) (string, error) {
		userID, _ := authmiddleware.GetUserID(r.Context())
		return userID, nil
	}))
}

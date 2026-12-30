// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	authapp "github.com/janickiy/meet-space/internal/app/auth"
	callsapp "github.com/janickiy/meet-space/internal/app/calls"
	chatapp "github.com/janickiy/meet-space/internal/app/chat"
	conferencesapp "github.com/janickiy/meet-space/internal/app/conferences"
	engagementapp "github.com/janickiy/meet-space/internal/app/engagement"
	foldersapp "github.com/janickiy/meet-space/internal/app/folders"
	integrationsapp "github.com/janickiy/meet-space/internal/app/integrations"
	"github.com/janickiy/meet-space/internal/app/mediacrypto"
	notificationsapp "github.com/janickiy/meet-space/internal/app/notifications"
	personalapp "github.com/janickiy/meet-space/internal/app/personal"
	platformapp "github.com/janickiy/meet-space/internal/app/platform"
	profileapp "github.com/janickiy/meet-space/internal/app/profile"
	recordingsapp "github.com/janickiy/meet-space/internal/app/recordings"
	searchapp "github.com/janickiy/meet-space/internal/app/search"
	telemetryapp "github.com/janickiy/meet-space/internal/app/telemetry"
	"github.com/janickiy/meet-space/internal/config"
	healthinfra "github.com/janickiy/meet-space/internal/infrastructure/health"
	postgresinfra "github.com/janickiy/meet-space/internal/infrastructure/postgres"
	redisinfra "github.com/janickiy/meet-space/internal/infrastructure/redis"
	"github.com/janickiy/meet-space/internal/infrastructure/security"
	s3storage "github.com/janickiy/meet-space/internal/infrastructure/storage/s3"
	"github.com/janickiy/meet-space/internal/operations"
	httptransport "github.com/janickiy/meet-space/internal/transport/http"
	httpmiddleware "github.com/janickiy/meet-space/internal/transport/http/middleware"
	wstransport "github.com/janickiy/meet-space/internal/transport/websocket"
	authusecase "github.com/janickiy/meet-space/internal/usecase/auth"
	callsusecase "github.com/janickiy/meet-space/internal/usecase/calls"
	chatusecase "github.com/janickiy/meet-space/internal/usecase/chat"
	conferenceusecase "github.com/janickiy/meet-space/internal/usecase/conferences"
	foldersusecase "github.com/janickiy/meet-space/internal/usecase/folders"
	mediausecase "github.com/janickiy/meet-space/internal/usecase/media"
	notificationsusecase "github.com/janickiy/meet-space/internal/usecase/notifications"
	personalusecase "github.com/janickiy/meet-space/internal/usecase/personal"
	platformusecase "github.com/janickiy/meet-space/internal/usecase/platform"
	profileusecase "github.com/janickiy/meet-space/internal/usecase/profile"
	realtimeusecase "github.com/janickiy/meet-space/internal/usecase/realtime"
	"github.com/janickiy/meet-space/internal/usecase/recorder"
	recordingsusecase "github.com/janickiy/meet-space/internal/usecase/recordings"
	searchusecase "github.com/janickiy/meet-space/internal/usecase/search"
)

// RunAPI запускает API с настроенными зависимостями и сообщает о сбоях при запуске или завершении работы.
//
// @returns:
//   - result1: nil при успешном выполнении; в противном случае — ошибка валидации, доступа, транспорта или сохранения данных.
func RunAPI() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	adminConfig, err := config.LoadAdmin(cfg.StageSeven.PublicURL, cfg.TrustedProxies)
	if err != nil {
		return err
	}
	if adminConfig.Enabled && adminConfig.HTTPPort == cfg.APIPort {
		return fmt.Errorf("ADMIN_HTTP_PORT must differ from APP_PORT")
	}
	// Проверьте это только при запуске API: рабочие записи и команда миграции не выдают JWTs.
	tokens, err := security.NewTokenService(cfg.JWTSecret)
	if err != nil {
		return err
	}
	realtimeConfig, err := config.LoadRealtime()
	if err != nil {
		return err
	}
	mediaConfig, err := config.LoadMedia()
	if err != nil {
		return err
	}
	logger := slog.New(operations.NewErrorHandler(slog.NewJSONHandler(os.Stdout, nil))).With("service", "api", "instance_id", hostname())
	slog.SetDefault(logger)
	db, err := postgresinfra.Connect(cfg.PostgresDSN)
	if err != nil {
		return err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	defer sqlDB.Close()
	errorRecorder, stopErrorLogging := startErrorLogging(db)
	defer stopErrorLogging()
	if err := postgresinfra.RunStartupMigrations(db, "database/migrations"); err != nil {
		return err
	}
	settings, err := runtimeSettingsWithMedia(cfg, mediaConfig, db)
	if err != nil {
		return err
	}
	s3Client, err := s3storage.NewClient(context.Background(), cfg.MinIOEndpoint, cfg.MinIOAccessKey, cfg.MinIOSecretKey, cfg.MinIOBucket, cfg.MinIOUseSSL)
	if err != nil {
		return err
	}
	defer s3Client.Close()
	s3Client.SetPublicEndpoint(cfg.MinIOPublicOrigin)
	redisClient, err := redisinfra.NewClient(context.Background(), cfg.RedisAddr, cfg.RedisPassword, cfg.RedisDB)
	if err != nil {
		return err
	}
	defer redisClient.Close()
	rateLimiter := redisinfra.NewRateLimiter(redisClient)

	repository := postgresinfra.NewRecordRepository(db).WithSettings(settings)
	service := recorder.NewService(repository, s3Client)
	sqlDB.SetMaxOpenConns(cfg.Operations.DBMaxOpen)
	sqlDB.SetMaxIdleConns(cfg.Operations.DBMaxIdle)
	sqlDB.SetConnMaxLifetime(cfg.Operations.DBLifetime)
	ops := operations.New("api", hostname(), cfg.Operations, map[string]operations.Check{
		"postgres": sqlDB.PingContext,
		"redis":    func(ctx context.Context) error { return redisClient.Ping(ctx).Err() },
		"minio":    s3Client.Check,
	})
	registerErrorLoggingMetrics(ops, errorRecorder)
	router := httptransport.NewRouter(ops.Middleware(), httpmiddleware.RateLimit(rateLimiter, rateLimitConfig(cfg)))
	ops.RegisterGin(router)
	httptransport.RegisterClientErrorRoutes(router, telemetryapp.NewHandler(os.Getenv("CLIENT_TELEMETRY_ENABLED") == "true", slog.Default(), ops.Registry), rateLimiter)
	if err := router.SetTrustedProxies(cfg.TrustedProxies); err != nil {
		return fmt.Errorf("HTTP_TRUSTED_PROXIES: %w", err)
	}
	users := postgresinfra.NewUserRepository(db)
	authService, err := authusecase.NewService(users, security.PasswordHasher{}, tokens)
	if err != nil {
		return err
	}
	sessions := postgresinfra.NewAuthSessionRepository(db)
	authService.WithSessions(sessions)
	directoryService := newDirectoryService(db, settings)
	authService.WithLDAP(directoryService).WithAuthenticationPolicy(settings)
	verificationCipher, err := security.NewProviderTokens(cfg.StageSeven.EncryptionKey)
	if err != nil {
		return err
	}
	authService.WithEmailVerification(settings, postgresinfra.NewEmailVerificationRepository(db), verificationCipher)
	var recoveryCipher authusecase.VerificationCipher
	if verificationCipher != nil {
		recoveryCipher = verificationCipher
	}
	authService.WithPasswordRecovery(settings, postgresinfra.NewPasswordRecoveryRepository(db), recoveryCipher)
	conferenceRepository := postgresinfra.NewConferenceRepository(db).WithSettings(settings)
	conferenceService := conferenceusecase.NewService(conferenceRepository, users, security.GenerateInviteCode)
	store := redisinfra.NewRealtimeStore(redisClient, realtimeConfig.Namespace)
	hub, err := realtimeusecase.NewHub(postgresinfra.NewSessionRepository(db), store, realtimeConfig.SessionTTL, logger)
	if err != nil {
		return err
	}
	// До запуска HTTP у хаба уже есть фоновые подписки.
	starting := true
	defer func() {
		if starting {
			hub.Shutdown()
		}
	}()
	ops.Checks["realtime"] = hub.Check
	engagementService := realtimeusecase.NewEngagement(postgresinfra.NewSessionRepository(db), hub)
	notificationBus := redisinfra.NewNotificationBus(redisClient, realtimeConfig.Namespace)
	notificationService := notificationsusecase.NewService(postgresinfra.NewNotificationRepository(db).DisableLegacyReminders(), notificationBus)
	conferenceChatRepository := postgresinfra.NewChatRepository(db)
	chatService, err := chatusecase.NewService(context.Background(), conferenceChatRepository, s3Client, hub)
	if err != nil {
		return fmt.Errorf("chat initialization: %w", err)
	}
	chatService.WithSettings(settings)
	personalRepository := postgresinfra.NewPersonalRepository(db)
	personalEvents := &personalusecase.Events{Members: personalRepository, Bus: notificationBus}
	personalAssets, err := personalusecase.NewAssetService(context.Background(), postgresinfra.NewPersonalAssetRepository(db), s3Client, personalEvents)
	if err != nil {
		return fmt.Errorf("personal assets initialization: %w", err)
	}
	personalChatRepository := postgresinfra.NewDirectChatRepository(db)
	personalChat, err := chatusecase.NewService(context.Background(), personalChatRepository, s3Client, personalEvents)
	if err != nil {
		return fmt.Errorf("personal chat initialization: %w", err)
	}
	personalChat.WithSettings(settings)
	userPresence := redisinfra.NewUserPresence(redisClient, realtimeConfig.Namespace, realtimeConfig.SessionTTL)
	globalWS := wstransport.NewUserHandler(authService, redisinfra.NewRealtimeStore(redisClient, realtimeConfig.Namespace+":user-ws"), rateLimiter, realtimeConfig, notificationBus, userPresence, personalRepository)
	authService.WithPasswordResetObserver(func(userID string) { hub.DisconnectUser(userID); globalWS.DisconnectUser(userID) })
	globalWS.RegisterRoutes(router)
	personalHandler := &personalapp.Handler{Repo: personalRepository, Events: personalEvents, Presence: userPresence}
	httptransport.RegisterProfileAvatarRoutes(router, &profileapp.AvatarHandler{Service: profileusecase.NewAvatarService(users)}, httpmiddleware.Authenticate(authService), personalHandler.AccountOnly, rateLimiter)
	callService := &callsusecase.Service{Repo: postgresinfra.NewCallRepository(db), Bus: notificationBus, Observer: hub}
	httptransport.RegisterCallRoutes(router, &callsapp.Handler{Service: callService}, httpmiddleware.Authenticate(authService), personalHandler.AccountOnly, rateLimiter)
	httptransport.RegisterChatSafetyRoutes(router, &chatapp.SafetyHandler{Repo: postgresinfra.NewChatSafetyRepository(db)}, httpmiddleware.Authenticate(authService), personalHandler.AccountOnly, rateLimiter)
	httptransport.RegisterPersonalRoutes(router, personalHandler, chatapp.NewHandler(personalChat).ForConversations().WithGroupDownloads(personalAssets), httpmiddleware.Authenticate(authService), rateLimiter)
	httptransport.RegisterPersonalSearchRoutes(router, &chatapp.SearchHandler{Service: &chatusecase.SearchService{Repo: personalChatRepository}}, httpmiddleware.Authenticate(authService), personalHandler.AccountOnly, rateLimiter)
	httptransport.RegisterPersonalAssetRoutes(router, personalapp.NewAssetHandler(personalAssets), httpmiddleware.Authenticate(authService), personalHandler.AccountOnly, rateLimiter)
	folderHandler := foldersapp.NewHandler(postgresinfra.NewFolderRepository(db), &foldersusecase.Events{Bus: notificationBus})
	httptransport.RegisterFolderRoutes(router, folderHandler, httpmiddleware.Authenticate(authService), rateLimiter)
	mediaTickets, err := security.NewMediaTickets(mediaConfig.TicketSecret, mediaConfig.TicketTTL)
	if err != nil {
		return err
	}
	mediaClient := mediausecase.NewHTTPClient(mediaConfig.InternalSecret, mediaConfig.OperationTimeout)
	defer mediaClient.Close()
	mediaController := mediausecase.NewController(redisinfra.NewMediaRegistry(redisClient, mediaConfig.Namespace), mediaTickets, mediaClient, hub, store, mediaConfig, realtimeConfig)
	mediaController.SetPolicyProvider(conferenceRepository)
	controlService := conferenceusecase.NewControlService(conferenceRepository, mediaController, hub)
	recordingRepository := postgresinfra.NewConferenceRecordingRepository(db).WithSettings(settings)
	recordingService := recordingsusecase.NewConferenceService(recordingRepository, service, hub, s3Client)
	hub.SetDisconnectObserver(realtimeusecase.DisconnectObservers{controlService, mediaController})
	conferenceService.SetObserver(hub)
	guestService := &conferenceusecase.GuestService{Repository: postgresinfra.NewGuestRepository(db), Tokens: tokens, Observer: hub}
	httptransport.RegisterGuestRoutes(router, &conferencesapp.GuestHandler{Service: guestService, Tokens: authService}, rateLimiter)
	httptransport.RegisterPlatformRoutes(router, authapp.NewHandler(authService).WithSessionCookies(cfg.StageSeven.PublicURL, !cfg.IsLocal()).WithLDAPProviders(directoryService), conferencesapp.NewHandler(conferenceService), httpmiddleware.Authenticate(authService))
	httptransport.RegisterControlRoutes(router, conferencesapp.NewControlHandler(controlService), httpmiddleware.Authenticate(authService))
	httptransport.RegisterConferenceRecordingRoutes(router, recordingsapp.NewHandler(recordingService), httpmiddleware.Authenticate(authService))
	encryptedRecordings := postgresinfra.NewMediaRecordingRepository(db, s3Client).WithSettings(settings)
	httptransport.RegisterMediaEncryptionRoutes(router, &mediacrypto.Handler{
		Directory: conferenceRepository, Recordings: encryptedRecordings,
	}, httpmiddleware.Authenticate(authService), rateLimiter)
	httptransport.RegisterChatRoutes(router, chatapp.NewHandler(chatService), httpmiddleware.Authenticate(authService), rateLimiter)
	httptransport.RegisterAttachmentPolicyRoutes(router, settings, httpmiddleware.Authenticate(authService))
	httptransport.RegisterChatActionRoutes(router, &chatapp.ActionHandler{Service: chatusecase.NewActionService(conferenceChatRepository, hub).WithPresence(userPresence, hub)}, httpmiddleware.Authenticate(authService), rateLimiter)
	notificationHandler := notificationsapp.NewHandler(notificationService, notificationBus, authService, rateLimiter, realtimeConfig.Namespace)
	ops.ConfigureDrain(func() { notificationHandler.BeginDrain(); globalWS.BeginDrain(true) }, func() int { return hub.LocalCount() + globalWS.LocalCount() })
	httptransport.RegisterNotificationRoutes(router, notificationHandler, httpmiddleware.Authenticate(authService))
	httptransport.RegisterEngagementRoutes(router, engagementapp.NewHandler(engagementService, rateLimiter, realtimeConfig.Namespace), httpmiddleware.Authenticate(authService))
	product, err := newProductServices(cfg, db)
	if err != nil {
		return fmt.Errorf("product initialization failed: %w", err)
	}
	httptransport.RegisterSearchRoutes(router, &searchapp.Handler{Service: &searchusecase.Service{Repo: postgresinfra.NewConferenceSearchRepository(db)}}, httpmiddleware.Authenticate(authService), rateLimiter)
	httptransport.RegisterIntegrationRoutes(router, integrationsapp.NewHandler(product.integrations), httpmiddleware.Authenticate(authService), rateLimiter)
	httptransport.RegisterInvitationRoutes(router, &conferencesapp.InvitationHandler{Service: &conferenceusecase.InvitationService{Repository: postgresinfra.NewConferenceInvitationRepository(db)}}, httpmiddleware.Authenticate(authService), rateLimiter)
	mediaReady := healthinfra.NewHTTPReady(mediaConfig.WorkerInternalURL)
	defer mediaReady.Close()
	platformRepository := postgresinfra.NewPlatformRepository(db)
	platformService := &platformusecase.Service{Repo: platformRepository, MediaWorker: mediaReady, APIReady: ops.Ready, DependencyStatuses: ops.DependencyStatuses}
	httptransport.RegisterPlatformStatusRoutes(router, &platformapp.Handler{Service: platformService, BuildVersion: platformusecase.BuildVersion()}, httpmiddleware.Authenticate(authService), platformRepository)
	wstransport.NewHandler(hub, authService, store, rateLimiter, realtimeConfig).SetMedia(mediaController).RegisterRoutes(router)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	var adminServer *http.Server
	if adminConfig.Enabled {
		resources := newAdminResources(db, cfg, realtimeConfig, mediaConfig, ops, s3Client, hub, settings)
		defer resources.Close()
		adminServer, err = NewAdminServer(adminConfig, db, resources, func(_ context.Context, userID string) error {
			hub.DisconnectUser(userID)
			globalWS.DisconnectUser(userID)
			return nil
		})
		if err != nil {
			return err
		}
		adminServer.Handler = ops.AdminHandler(adminServer.Handler)
	}
	listener, err := net.Listen("tcp", fmt.Sprintf(":%d", cfg.APIPort))
	if err != nil {
		return err
	}
	server := &http.Server{Handler: router, BaseContext: func(net.Listener) context.Context { return ctx }, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 * 1024}
	defer server.Close()
	failed := make(chan error, 2)
	var adminListener net.Listener
	if adminServer != nil {
		adminServer.BaseContext = func(net.Listener) context.Context { return ctx }
		adminListener, err = net.Listen("tcp", adminServer.Addr)
		if err != nil {
			_ = listener.Close()
			return fmt.Errorf("admin listener: %w", err)
		}
		defer adminServer.Close()
	}
	starting = false
	ops.StartMaintenance(ctx, controlService.Run,
		func(ctx context.Context) { runTokenRevocationCleanup(ctx, sessions, personalRepository) },
		func(ctx context.Context) { recorder.RunRetention(ctx, repository, s3Client) },
		func(ctx context.Context) { runEncryptedRecordingRetention(ctx, encryptedRecordings) },
		chatService.Run, personalChat.Run, personalAssets.Run, callService.Run, notificationService.Run)
	ops.Run(ctx)
	go runProfiling(ctx, ops)
	go sampleDatabase(ctx, sqlDB)
	if adminServer != nil {
		go func() { failed <- adminServer.Serve(adminListener) }()
	}
	server.ReadTimeout = cfg.Operations.HTTPReadTimeout
	go func() { failed <- server.Serve(listener) }()
	var serveErr error
	select {
	case serveErr = <-failed:
		if errors.Is(serveErr, http.ErrServerClosed) {
			serveErr = nil
		}
	case <-ctx.Done():
	}
	// http.Server.Shutdown не закрывает соединения WebSocket, уже переданные приложению.
	ops.Drain()
	notificationHandler.BeginDrain()
	globalWS.BeginDrain(true)
	stop()
	shutdown, cancel := context.WithTimeout(context.Background(), cfg.Operations.ShutdownTimeout)
	defer cancel()
	hubErr := hub.ShutdownContext(shutdown)
	err = errors.Join(serveErr, hubErr, server.Shutdown(shutdown))
	if adminServer != nil {
		err = errors.Join(err, adminServer.Shutdown(shutdown))
	}
	return errors.Join(err, globalWS.ShutdownContext(shutdown), ops.WaitMaintenance(shutdown))
}

// rateLimitConfig преобразует настройки приложения в конфигурацию HTTP-ограничителя скорости.
//
// @Parameters:
//   - cfg: управляемая оператором конфигурация и ограничения на обработку.
//
// @returns:
//   - result1: результирующая конфигурация ограничения скорости.
func rateLimitConfig(cfg config.Config) httpmiddleware.RateLimitConfig {
	window := cfg.RateLimitWindow
	defaultLimit := cfg.RateLimit.DefaultRPM

	// limit возвращает заданный лимит запросов или общий лимит, если значение неположительное.
	//
	// @Parameters:
	//   - value: лимит для конкретного маршрута.
	limit := func(value int) int {
		if value > 0 {
			return value
		}

		return defaultLimit
	}

	// path добавляет к маршруту префикс первой версии API.
	//
	// @Parameters:
	//   - route: путь без префикса API.
	path := func(route string) string {
		return httptransport.APIV1Prefix + route
	}
	qrLimit := cfg.RateLimit.AuthLoginIPRPM
	if qrLimit <= 0 || qrLimit > 10 {
		qrLimit = 10
	}
	rules := []httpmiddleware.Rule{
		{Method: "GET", Path: path("/conference-invites/:code"), Scope: "invite_lookup_ip", Limit: 60, Window: window, Key: httpmiddleware.ClientIPKey},
		{Method: "POST", Path: path("/auth/login"), Scope: "ip", Limit: limit(cfg.RateLimit.AuthLoginIPRPM), Window: window, Key: httpmiddleware.ClientIPKey},
		{Method: "POST", Path: path("/auth/qr/start"), Scope: "qr_start_ip", Limit: qrLimit, Window: time.Minute, Key: httpmiddleware.ClientIPKey},
		{Method: "POST", Path: path("/auth/qr/request"), Scope: "qr_request_ip", Limit: 240, Window: time.Minute, Key: httpmiddleware.ClientIPKey},
		{Method: "POST", Path: path("/auth/qr/approve"), Scope: "qr_approve_ip", Limit: qrLimit, Window: time.Minute, Key: httpmiddleware.ClientIPKey},
		{Method: "POST", Path: path("/auth/qr/preview"), Scope: "qr_preview_ip", Limit: 240, Window: time.Minute, Key: httpmiddleware.ClientIPKey},
		{Method: "POST", Path: path("/auth/qr/finish"), Scope: "qr_finish_ip", Limit: qrLimit, Window: time.Minute, Key: httpmiddleware.ClientIPKey},
		{Method: "POST", Path: path("/auth/ldap/login"), Scope: "ldap_login_ip", Limit: limit(cfg.RateLimit.AuthLoginIPRPM), Window: window, Key: httpmiddleware.ClientIPKey},
		{Method: "GET", Path: path("/auth/providers"), Scope: "auth_providers_ip", Limit: 60, Window: window, Key: httpmiddleware.ClientIPKey},
		{Method: "POST", Path: path("/auth/register"), Scope: "ip", Limit: limit(cfg.RateLimit.AuthRegisterIPRPM), Window: window, Key: httpmiddleware.ClientIPKey},
		{Method: "POST", Path: path("/auth/password-recovery"), Scope: "password_recovery_ip", Limit: 5, Window: time.Minute, Key: httpmiddleware.ClientIPKey},
		{Method: "POST", Path: path("/auth/reset-password"), Scope: "password_reset_ip", Limit: 5, Window: time.Minute, Key: httpmiddleware.ClientIPKey},
		{Method: "POST", Path: path("/auth/verify-email/resend"), Scope: "verification_resend_ip", Limit: 5, Window: time.Minute, Key: httpmiddleware.ClientIPKey},
		{Method: "POST", Path: path("/auth/verify-email"), Scope: "verification_ip", Limit: 20, Window: time.Minute, Key: httpmiddleware.ClientIPKey},
		{Method: "DELETE", Path: path("/auth/me"), Scope: "account_delete_ip", Limit: 5, Window: window, Key: httpmiddleware.ClientIPKey},
		{Method: "POST", Path: path("/auth/accounts/list"), Scope: "account_list_ip", Limit: 60, Window: window, Key: httpmiddleware.ClientIPKey},
		{Method: "POST", Path: path("/auth/accounts/switch"), Scope: "account_switch_ip", Limit: 30, Window: window, Key: httpmiddleware.ClientIPKey},
	}

	return httpmiddleware.RateLimitConfig{
		Enabled: cfg.RateLimitEnabled,
		Rules:   rules,
	}
}

// RunMigrations запускает миграции с настроенными зависимостями и распространяет ошибки запуска или
// завершения работы.
//
// @returns:
//   - result1: nil при успешном выполнении; в противном случае — ошибка валидации, доступа, транспорта или сохранения
//     данных.
func RunMigrations() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	db, err := postgresinfra.Connect(cfg.PostgresDSN)
	if err != nil {
		return err
	}

	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	migrationErr := postgresinfra.RunMigrations(db, "database/migrations")
	return errors.Join(migrationErr, sqlDB.Close())
}

// runTokenRevocationCleanup раз в минуту очищает по одному пакету истёкших отзывов токенов и данных
// переноса истории.
//
// @Parameters:
//   - ctx: контекст отмены и предельного времени операции.
//   - sessions: репозиторий сеансов и отметок об отзыве токенов.
//   - personal: репозиторий синхронизации данных шифрования.
func runTokenRevocationCleanup(ctx context.Context, sessions *postgresinfra.AuthSessionRepository, personal *postgresinfra.PersonalRepository) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		batch, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := errors.Join(sessions.PruneExpiredRevocations(batch), personal.PruneExpiredEncryptionSync(batch))
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Warn("token revocation cleanup failed", "event_type", "auth.revocation_cleanup_failed")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

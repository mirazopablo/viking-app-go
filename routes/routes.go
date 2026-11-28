package routes

import (
	"log"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/mirazopablo/viking-app-go/controllers"
	"github.com/mirazopablo/viking-app-go/middlewares"
	"github.com/mirazopablo/viking-app-go/repositories"
	"github.com/mirazopablo/viking-app-go/services"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"

	// Blank import required for Swagger documentation initialization
	_ "github.com/mirazopablo/viking-app-go/docs"
)

// CORSMiddleware configures CORS headers dynamically and handles preflight OPTIONS requests.
func CORSMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		// Capture the Origin header sent by the browser
		origin := c.Request.Header.Get("Origin")
		if origin != "" {
			// Reflect the exact client origin to comply with W3C CORS specification
			// when Access-Control-Allow-Credentials is set to true.
			// Note: In strict production environments, validate 'origin' against a whitelist slice.
			c.Writer.Header().Set("Access-Control-Allow-Origin", origin)
		} else {
			// Fallback for non-browser clients (e.g., curl, Postman, server-to-server)
			c.Writer.Header().Set("Access-Control-Allow-Origin", "*")
		}
		c.Writer.Header().Set("Access-Control-Allow-Credentials", "true")
		c.Writer.Header().Set("Access-Control-Allow-Headers", "Content-Type, Content-Length, Accept-Encoding, X-CSRF-Token, Authorization, accept, origin, Cache-Control, X-Requested-With")
		c.Writer.Header().Set("Access-Control-Allow-Methods", "POST, OPTIONS, GET, PUT, DELETE, PATCH")
		// Handle Private Network Access (PNA) preflight from modern Chromium-based browsers
		if c.Request.Header.Get("Access-Control-Request-Private-Network") == "true" {
			c.Writer.Header().Set("Access-Control-Allow-Private-Network", "true")
		}
		// Intercept and terminate OPTIONS preflight requests immediately with 204 No Content
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	}
}

// SetupRouter initializes Gin engine, middleware, controllers, and routes.
func SetupRouter() *gin.Engine {
	// Set Gin to ReleaseMode to suppress debug warnings and route dumping in production
	gin.SetMode(gin.ReleaseMode)

	r := gin.New()

	// Attach custom conditional logger and panic recovery middlewares
	r.Use(middlewares.CustomLoggerMiddleware())
	r.Use(middlewares.CustomRecoveryMiddleware())

	// Enable CORS Middleware for Swagger UI and frontend applications
	r.Use(CORSMiddleware())

	// Initialize Repositories
	roleRepo := repositories.NewRoleRepository()
	userRepo := repositories.NewUserRepository()
	deviceRepo := repositories.NewDeviceRepository()
	workOrderRepo := repositories.NewWorkOrderRepository()
	diagnosticPointRepo := repositories.NewDiagnosticPointRepository()
	pushSubscriptionRepo := repositories.NewPushSubscriptionRepository()
	notificationHistoryRepo := repositories.NewNotificationHistoryRepository()
	budgetRepo := repositories.NewBudgetRepository()
	bookingRepo := repositories.NewBookingRepository()
	deviceTokenRepo := repositories.NewDeviceTokenRepository()

	// Initialize Services
	roleService := services.NewRoleService(roleRepo)
	jwtService := services.NewJWTService()
	userService := services.NewUserService(userRepo, roleRepo, jwtService)
	deviceService := services.NewDeviceService(deviceRepo, userService)
	notificationService := services.NewNotificationService(pushSubscriptionRepo, notificationHistoryRepo, workOrderRepo)
	workOrderService := services.NewWorkOrderService(workOrderRepo, userRepo, deviceRepo, diagnosticPointRepo, notificationService)
	diagnosticPointService := services.NewDiagnosticPointService(diagnosticPointRepo, workOrderRepo, userRepo, notificationService)
	budgetService := services.NewBudgetService(budgetRepo, workOrderRepo, diagnosticPointRepo, notificationService)

	calendarProvider, err := services.NewGoogleCalendarProvider()
	if err != nil {
		log.Fatalf("[routes/routes.go] [SetupRouter] Failed to initialize Google Calendar Provider: %v", err)
	}
	bookingService := services.NewBookingService(bookingRepo, calendarProvider, userRepo, workOrderRepo)

	webhookDebounceService := services.NewWebhookDebounceService()

	// Initialize Controllers
	homeCtrl := controllers.NewHomeController()
	roleCtrl := controllers.NewRoleController(roleService)
	fileCtrl := controllers.NewFileController()
	authCtrl := controllers.NewAuthController(userService)
	userCtrl := controllers.NewUserController(userService, jwtService)
	deviceCtrl := controllers.NewDeviceController(deviceService)
	userRoleCtrl := controllers.NewUserRoleController(roleService)
	workOrderCtrl := controllers.NewWorkOrderController(workOrderService)
	diagnosticPointCtrl := controllers.NewDiagnosticPointController(diagnosticPointService)
	notificationCtrl := controllers.NewNotificationController(notificationService)
	budgetCtrl := controllers.NewBudgetController(budgetService)
	bookingCtrl := controllers.NewBookingController(bookingService)
	webhookCtrl := controllers.NewWebhookController(webhookDebounceService)
	pushCtrl := controllers.NewPushController(deviceTokenRepo)
	invoiceCtrl := controllers.NewInvoiceController()
	accountingCtrl := controllers.NewAccountingController()
	//automationCtrl := controllers.NewAutomationController(bookingService)

	// Swagger UI Route (Always Public)
	r.GET("/swagger/*any", ginSwagger.WrapHandler(swaggerFiles.Handler))

	// =========================================================================
	// PUBLIC ROUTES (No Bearer token required)
	// =========================================================================
	publicAuth := r.Group("/auth")
	{
		// Login is strictly public to generate tokens
		publicAuth.POST("/login", authCtrl.AuthenticateUser)
		// Validate is public so frontends can verify token validity
		publicAuth.GET("/validate", authCtrl.ValidateToken)

		// File serving is public so native Image components in apps can display evidence without custom headers
		publicAuth.GET("/uploads/*filepath", fileCtrl.ServeFile)

		// NOTE FOR DEPLOYMENT: If you need to create your initial admin user/role
		// on a clean server, temporarily move the /signup or /roles routes here!
	}

	publicWorkOrder := r.Group("/public/work-order")
	{
		publicWorkOrder.POST("/status", workOrderCtrl.GetPublicStatus)
		publicWorkOrder.POST("/status-by-dni", workOrderCtrl.GetPublicStatusByDni)
		publicWorkOrder.GET("/budget/:workOrderId", budgetCtrl.GetPublicBudgetByWorkOrder)
	}

	publicNotifications := r.Group("/public/notifications")
	{
		publicNotifications.POST("/subscribe", notificationCtrl.Subscribe)
		publicNotifications.POST("/unsubscribe", notificationCtrl.Unsubscribe)
		publicNotifications.GET("/history", notificationCtrl.GetHistory)
		publicNotifications.POST("/mark-read", notificationCtrl.MarkAsRead)
	}

	apiV1 := r.Group("/api/v1")
	{
		apiV1.GET("/bookings/availability", bookingCtrl.GetAvailability)
		apiV1.POST("/bookings", bookingCtrl.CreateBooking)

		// Webhook for Evolution API (Public)
		apiV1.POST("/webhook/whatsapp", webhookCtrl.HandleWhatsAppWebhook)

		// Protected Booking Management Routes (Staff Only)
		bookingsProtected := apiV1.Group("/bookings")
		bookingsProtected.Use(middlewares.AuthMiddleware(jwtService), middlewares.RequireStaffMiddleware())
		{
			bookingsProtected.GET("/today", bookingCtrl.GetTodayBookings)
			bookingsProtected.GET("/tomorrow", bookingCtrl.GetTomorrowBookings)
			bookingsProtected.GET("/date/:date", bookingCtrl.GetBookingsByDate)
			bookingsProtected.GET("/client/:phone", bookingCtrl.GetClientByPhone)
			bookingsProtected.PATCH("/:id/status", bookingCtrl.UpdateBookingStatus)
			bookingsProtected.PATCH("/:id/bot-status", bookingCtrl.UpdateBotStatus)
			bookingsProtected.POST("/:id/check-in", bookingCtrl.CheckInBooking)
		}

		// Protected Bot Context Routes (Staff Only)
		botProtected := apiV1.Group("/bot")
		botProtected.Use(middlewares.AuthMiddleware(jwtService), middlewares.RequireStaffMiddleware())
		{
			botProtected.GET("/context/:phone", bookingCtrl.GetBotContext)
		}

		// Booking Blocks Routes (Protected - Staff Only)
		bookingBlocks := apiV1.Group("/bookings/blocks")
		bookingBlocks.Use(middlewares.AuthMiddleware(jwtService), middlewares.RequireStaffMiddleware())
		{
			bookingBlocks.GET("", bookingCtrl.ListBlocks)
			bookingBlocks.POST("", bookingCtrl.CreateBlock)
			bookingBlocks.DELETE("/:id", bookingCtrl.DeleteBlock)
		}

		// Invoice Routes (Protected - Staff Only)
		invoiceGroup := apiV1.Group("/invoices")
		invoiceGroup.Use(middlewares.AuthMiddleware(jwtService), middlewares.RequireStaffMiddleware())
		{
			invoiceGroup.POST("", invoiceCtrl.CreateInvoice)
			invoiceGroup.POST("/import-manual", invoiceCtrl.ImportManualInvoice)
			invoiceGroup.GET("", invoiceCtrl.GetInvoices)
			invoiceGroup.GET("/:id", invoiceCtrl.GetInvoiceByID)
		}

		// Sales Notes Routes (Protected - Internal non-fiscal sales, Staff Only)
		salesNotesGroup := apiV1.Group("/sales-notes")
		salesNotesGroup.Use(middlewares.AuthMiddleware(jwtService), middlewares.RequireStaffMiddleware())
		{
			salesNotesGroup.POST("", accountingCtrl.CreateSalesNote)
			salesNotesGroup.GET("", accountingCtrl.GetSalesNotes)
			salesNotesGroup.GET("/:id", accountingCtrl.GetSalesNoteByID)
			salesNotesGroup.POST("/:id/fiscalize", accountingCtrl.FiscalizeSalesNote)
		}

		// Accounting Dashboard Routes (Protected - Staff Only)
		accountingGroup := apiV1.Group("/accounting")
		accountingGroup.Use(middlewares.AuthMiddleware(jwtService), middlewares.RequireStaffMiddleware())
		{
			accountingGroup.GET("/dashboard", accountingCtrl.GetDashboardMetrics)
		}

		// // Automation Routes (Internal APIs for n8n/Evolution)
		// automationTasks := apiV1.Group("/automation/tasks")
		// {
		// 	automationTasks.GET("/tomorrow", automationCtrl.GetTomorrowTasks)
		// 	automationTasks.PATCH("/:id/status", automationCtrl.UpdateTaskStatus)
		// 	automationTasks.PATCH("/:id/bot-status", automationCtrl.UpdateTaskBotStatus)
		// 	automationTasks.DELETE("/:id", automationCtrl.DeleteTask)
		// }
	}

	// =========================================================================
	// PRIVATE ROUTES (Protected by Bearer JWT Middleware + Staff Role)
	// =========================================================================
	privateApi := r.Group("/api")
	privateApi.Use(middlewares.AuthMiddleware(jwtService), middlewares.RequireStaffMiddleware())
	{
		// Home Controller
		privateApi.GET("/", homeCtrl.Greeting)

		// User Controller Endpoints
		userGroup := privateApi.Group("/user")
		{
			userGroup.POST("/save", userCtrl.SaveUser)
			userGroup.PATCH("/update/:id", userCtrl.UpdateUser)
			userGroup.PUT("/update/:id", userCtrl.UpdateUser)
			userGroup.GET("/search", userCtrl.SearchUser)
			userGroup.GET("/autocomplete", userCtrl.AutocompleteUser)
			userGroup.GET("/current", userCtrl.GetCurrentUser)
			userGroup.DELETE("/delete/:id", userCtrl.DeleteUser)
		}

		// Device Controller Endpoints
		deviceGroup := privateApi.Group("/device")
		{
			deviceGroup.POST("/save", deviceCtrl.RegisterDevice)
			deviceGroup.PATCH("/update/:id", deviceCtrl.UpdateDevice)
			deviceGroup.PUT("/update/:id", deviceCtrl.UpdateDevice)
			deviceGroup.GET("/search", deviceCtrl.SearchDevice)
			deviceGroup.DELETE("/delete/:id", deviceCtrl.DeleteDevice)
		}

		// User Role Controller Endpoints
		userRoleGroup := privateApi.Group("/user-roles")
		{
			userRoleGroup.GET("/user-permission", userRoleCtrl.GetUserPermission)
			userRoleGroup.GET("/is-staff", userRoleCtrl.IsUserStaff)
		}

		// Work Order Controller Endpoints
		workOrderGroup := privateApi.Group("/work-order")
		{
			workOrderGroup.POST("/save", workOrderCtrl.SaveWorkOrder)
			workOrderGroup.PATCH("/update/:orderId", workOrderCtrl.UpdateWorkOrderStatus)
			workOrderGroup.PATCH("/regenerate-code/:orderId", workOrderCtrl.RegenerateSecurityCode)
			workOrderGroup.GET("/search", workOrderCtrl.SearchWorkOrder)
			workOrderGroup.GET("/:orderId", workOrderCtrl.GetWorkOrderByID)
			workOrderGroup.DELETE("/delete/:orderId", workOrderCtrl.DeleteWorkOrder)
		}

		// Diagnostic Point Controller Endpoints
		diagnosticPointGroup := privateApi.Group("/diagnostic-points")
		{
			diagnosticPointGroup.POST("/add", diagnosticPointCtrl.AddDiagnosticPoint)
			diagnosticPointGroup.GET("/by-work-order/:workOrderId/client/:clientId", diagnosticPointCtrl.GetDiagnosticPointsByWorkOrderAndClient)
			diagnosticPointGroup.GET("/by-work-order/:workOrderId", diagnosticPointCtrl.GetDiagnosticPointsByWorkOrder)
			diagnosticPointGroup.DELETE("/delete/:id", diagnosticPointCtrl.DeleteDiagnosticPoint)
		}

		// Budget Controller Endpoints
		budgetGroup := privateApi.Group("/budget")
		{
			budgetGroup.POST("/save", budgetCtrl.SaveBudget)
			budgetGroup.GET("/by-work-order/:workOrderId", budgetCtrl.GetBudgetByWorkOrder)
			budgetGroup.PATCH("/update-status/:id", budgetCtrl.UpdateBudgetStatus)
			budgetGroup.POST("/:id/convert-to-sale-note", accountingCtrl.ConvertBudgetToSaleNote)
			budgetGroup.DELETE("/delete/:id", budgetCtrl.DeleteBudget)
			budgetGroup.DELETE("/:id", budgetCtrl.DeleteBudget)
		}
		// Push Notifications Controller Endpoints
		pushGroup := privateApi.Group("/push")
		{
			pushGroup.POST("/register", pushCtrl.RegisterToken)
			pushGroup.POST("/unregister", pushCtrl.UnregisterToken)
		}
	}

	privateAuth := r.Group("/auth")
	privateAuth.Use(middlewares.AuthMiddleware(jwtService), middlewares.RequireStaffMiddleware())
	{
		// Signup is protected so only logged-in admins can register new users
		privateAuth.POST("/signup", authCtrl.RegisterUser)

		// Role Controller Endpoints (Under /auth/roles as specified in openapi.yaml)
		privateAuth.GET("/roles", roleCtrl.GetAllRoles)
		privateAuth.GET("/roles/:id", roleCtrl.GetRoleByID)
		privateAuth.POST("/roles", roleCtrl.CreateRole)
		privateAuth.PUT("/roles/:id", roleCtrl.UpdateRole)
		privateAuth.DELETE("/roles/:id", roleCtrl.DeleteRole)
	}

	return r
}

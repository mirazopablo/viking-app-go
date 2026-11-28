package main

import (
	"log"
	"net/http"
	"time"

	"github.com/mirazopablo/viking-app-go/config"
	"github.com/mirazopablo/viking-app-go/models"
	"github.com/mirazopablo/viking-app-go/repositories"
	"github.com/mirazopablo/viking-app-go/routes"
	"github.com/mirazopablo/viking-app-go/services"
	"github.com/mirazopablo/viking-app-go/workers"
)

// @title Viking-App ApiREST
// @version 1.0
// @description Documentación de mi API Rest
// @description
// @description Para autenticarte:
// @description 1. Usa el endpoint /auth/login para obtener el token
// @description 2. Copia el token devuelto
// @description 3. Click en el botón 'Authorize' (🔓) arriba
// @description 4. Pega el token en el campo 'Value' (incluye 'Bearer ')
// @contact.name mirazopablo
// @contact.email mirazopablo@gmail.com
// @host 0.0.0.0:8080
// @BasePath /
// @securityDefinitions.apikey bearer-jwt
// @in header
// @name Authorization
func main() {
	// 1. Load environment variables from .env
	config.LoadConfig()

	// 2. Connect to PostgreSQL database
	config.ConnectDatabase()

	// 3. Perform database auto-migration for models including PushSubscription, NotificationHistory & Budget
	services.InitFirebase()
	deviceTokenRepo := repositories.NewDeviceTokenRepository()
	err := config.DB.AutoMigrate(
		&models.Role{}, &models.User{}, &models.UserRole{},
		&models.Device{}, &models.WorkOrder{}, &models.DiagnosticPoint{},
		&models.PushSubscription{}, &models.NotificationHistory{},
		&models.Budget{}, &models.Booking{},
		&models.DeviceToken{},
		&models.Invoice{},
		&models.InvoiceItem{},
		&models.AFIPAuthToken{},
		&models.SalesNote{},
		&models.SalesNoteItem{},
	)
	if err != nil {
		log.Fatalf("[main.go] [main] Database auto-migration failed: %v", err)
	}

	// Replace legacy global unique index on bookings(date, time_slot_id) with a partial unique index
	// so cancelled/expired bookings release the slot while preserving historical audit rows.
	if err := config.DB.Exec(`DROP INDEX IF EXISTS idx_date_timeslot`).Error; err != nil {
		log.Printf("[main.go] [main] Warning dropping legacy idx_date_timeslot: %v", err)
	}
	if err := config.DB.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS idx_date_timeslot_active ON bookings (date, time_slot_id) WHERE status NOT IN ('cancelled', 'expired')`).Error; err != nil {
		log.Fatalf("[main.go] [main] Failed to create partial unique index idx_date_timeslot_active: %v", err)
	}

	// 4. Start scheduled background jobs after migrations are guaranteed to be applied
	bookingRepo := repositories.NewBookingRepository()
	var calProv services.CalendarProvider
	if cal, calErr := services.NewGoogleCalendarProvider(); calErr != nil {
		log.Printf("[main.go] [main] Warning initializing Google Calendar Provider for workers: %v", calErr)
	} else {
		calProv = cal
	}
	workers.StartCronJobs(deviceTokenRepo, bookingRepo, calProv)

	// 5. Initialize Gin router and endpoints
	r := routes.SetupRouter()

	// 6. Start HTTP server
	port := ":" + config.AppConfig.ServerPort

	log.Printf("App is running on port %s", port)
	srv := &http.Server{
		Addr:         port,
		Handler:      r,
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 15 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("[main.go] [main] Server failed to start: %v", err)
	}
}

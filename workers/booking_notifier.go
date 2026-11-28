package workers

import (
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/mirazopablo/viking-app-go/config"
	"github.com/mirazopablo/viking-app-go/models"
	"github.com/mirazopablo/viking-app-go/repositories"
	"github.com/mirazopablo/viking-app-go/services"
	"github.com/robfig/cron/v3"
)

var argTimezone *time.Location

func init() {
	loc, err := time.LoadLocation("America/Argentina/Buenos_Aires")
	if err != nil {
		log.Printf("[workers/booking_notifier.go] [init] Error al cargar la zona horaria: %v", err)
		argTimezone = time.Local
	} else {
		argTimezone = loc
	}
}

// StartCronJobs initializes and starts all background scheduled tasks.
func StartCronJobs(deviceTokenRepo repositories.DeviceTokenRepository, bookingRepo repositories.BookingRepository, calProv services.CalendarProvider) {
	c := cron.New(cron.WithLocation(argTimezone))

	// FASE 1: Resumen Diario a las 20:00 hs
	_, err := c.AddFunc("0 20 * * *", func() {
		notifyTomorrowBookings(deviceTokenRepo)
	})
	if err != nil {
		log.Printf("[workers/booking_notifier.go] [StartCronJobs] Error al programar la Fase 1: %v", err)
	}

	// FASE 2: Expiración horaria de turnos sin seña (pending_confirmation) según BOOKING_PENDING_TTL_HOURS
	if rawTTL := strings.TrimSpace(os.Getenv("BOOKING_PENDING_TTL_HOURS")); rawTTL != "" {
		ttlHours, convErr := strconv.Atoi(rawTTL)
		if convErr != nil || ttlHours < 0 {
			log.Printf("[workers/booking_notifier.go] [StartCronJobs] Valor inválido para BOOKING_PENDING_TTL_HOURS=%q; expiración desactivada", rawTTL)
		} else if ttlHours > 0 {
			_, expErr := c.AddFunc("0 * * * *", func() {
				expirePendingBookings(bookingRepo, calProv, ttlHours)
			})
			if expErr != nil {
				log.Printf("[workers/booking_notifier.go] [StartCronJobs] Error al programar expiración de turnos: %v", expErr)
			} else {
				log.Printf("[workers/booking_notifier.go] [StartCronJobs] Expiración automática de turnos pending_confirmation activa (TTL: %dh)", ttlHours)
			}
		}
	}

	c.Start()
}

func expirePendingBookings(bookingRepo repositories.BookingRepository, calProv services.CalendarProvider, ttlHours int) {
	if bookingRepo == nil || ttlHours <= 0 {
		return
	}

	cutoff := time.Now().Add(-time.Duration(ttlHours) * time.Hour)
	expiredBookings, err := bookingRepo.FindExpiredPendingBookings(cutoff)
	if err != nil {
		log.Printf("[workers/booking_notifier.go] [expirePendingBookings] Error al consultar turnos expirados: %v", err)
		return
	}

	if len(expiredBookings) == 0 {
		return
	}

	expiredCount := 0
	for _, b := range expiredBookings {
		if err := bookingRepo.UpdateStatus(b.ID, "expired"); err != nil {
			log.Printf("[workers/booking_notifier.go] [expirePendingBookings] Error al expirar turno %s: %v", b.ID, err)
			continue
		}
		expiredCount++

		if b.GoogleEventID != "" && calProv != nil {
			if delErr := calProv.DeleteEvent(b.GoogleEventID); delErr != nil {
				log.Printf("[workers/booking_notifier.go] [expirePendingBookings] Aviso al eliminar evento %s de Calendar para turno %s: %v", b.GoogleEventID, b.ID, delErr)
			}
		}
	}

	if expiredCount > 0 {
		log.Printf("[workers/booking_notifier.go] [expirePendingBookings] Se expiraron %d turno(s) pending_confirmation con más de %dh", expiredCount, ttlHours)
	}
}

func notifyTomorrowBookings(tokenRepo repositories.DeviceTokenRepository) {
	nowArg := time.Now().In(argTimezone)
	tomorrowDate := nowArg.AddDate(0, 0, 1).Format("2006-01-02")

	var count int64
	err := config.DB.Model(&models.Booking{}).
		Where("date = ? AND type = ?", tomorrowDate, "booking").
		Count(&count).Error

	if err != nil {
		log.Printf("[workers/booking_notifier.go] [notifyTomorrowBookings] Error al contar los turnos de mañana: %v", err)
		return
	}

	if count == 0 {
		return
	}

	tokens, err := tokenRepo.GetAllTokens()
	if err != nil {
		log.Printf("[workers/booking_notifier.go] [notifyTomorrowBookings] Error al obtener los tokens de los dispositivos: %v", err)
		return
	}
	
	if len(tokens) == 0 {
		return
	}

	title := "Resumen de Agenda 📅"
	body := fmt.Sprintf("Mañana tienes %d turno(s) agendado(s). Revisa la app para más detalles.", count)
	
	services.SendMulticastPushNotification(tokens, title, body)
}

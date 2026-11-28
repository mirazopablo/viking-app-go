package services

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/mirazopablo/viking-app-go/apperrors"
	"github.com/mirazopablo/viking-app-go/config"
	"github.com/mirazopablo/viking-app-go/models"
	"github.com/mirazopablo/viking-app-go/repositories"
	"github.com/mirazopablo/viking-app-go/utils"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	slotIDRegex = regexp.MustCompile(`^slot_([01][0-9]|2[0-3])[0-5][0-9]$`)
	hhmmRegex   = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
)

// BookingService defines business logic for managing bookings and Calendar sync.
type BookingService interface {
	GetAvailability(date string, deviceType string, minLeadHours int) (*models.AvailabilityResponseDto, error)
	CreateBooking(dto *models.BookingCreateDto) (*models.BookingResponseDto, error)
	CheckInBooking(bookingID string, dto *models.BookingCheckInDto, staffID string) (*models.WorkOrderResponseDto, error)
	GetBookingsByDate(date string) ([]models.Booking, error)
	UpdateBookingStatus(id string, dto *models.UpdateBookingStatusDto) error
	UpdateBotStatus(id string, dto *models.UpdateBotStatusDto) error
	DeleteBooking(id string) error
	ListBlocks() ([]models.BlockResponseDto, error)
	CreateBlock(dto *models.BlockCreateDto) (*models.BlockResponseDto, error)
	DeleteBlock(id string) error
	GetClientByPhone(phone string) (*models.User, error)
	GetBotContext(phone string) (*models.BotClientContextDto, error)
}

type bookingServiceImpl struct {
	repo          repositories.BookingRepository
	calendarProv  CalendarProvider
	userRepo      repositories.UserRepository
	workOrderRepo repositories.WorkOrderRepository
}

// NewBookingService instantiates a new BookingService.
func NewBookingService(
	repo repositories.BookingRepository,
	calProv CalendarProvider,
	userRepo repositories.UserRepository,
	workOrderRepo repositories.WorkOrderRepository,
) BookingService {
	return &bookingServiceImpl{
		repo:          repo,
		calendarProv:  calProv,
		userRepo:      userRepo,
		workOrderRepo: workOrderRepo,
	}
}

func getDynamicSlots(isGeneral bool) []models.TimeSlotDto {
	// Generating slots dynamically instead of hardcoding
	var times []string
	if isGeneral {
		times = []string{
			"10:00", "10:30", "11:00", "11:30", "12:00", "12:30",
			"17:00", "17:30", "18:00", "18:30", "19:00", "19:30", "20:00", "20:30",
		}
	} else {
		times = []string{"09:30", "11:00", "17:30", "19:30"}
	}

	slots := make([]models.TimeSlotDto, 0, len(times))
	for _, t := range times {
		parsed, _ := time.Parse("15:04", t)
		id := fmt.Sprintf("slot_%s", parsed.Format("1504"))
		slots = append(slots, models.TimeSlotDto{ID: id, Time: parsed.Format("03:04 PM")})
	}
	return slots
}

func (s *bookingServiceImpl) GetAvailability(date string, deviceType string, minLeadHours int) (*models.AvailabilityResponseDto, error) {
	cleanDate := extractDate(date)
	loc := loadArgentinaLocation()

	parsedDate, err := time.ParseInLocation("2006-01-02", cleanDate, loc)
	if err != nil {
		return nil, apperrors.NewBadRequest(apperrors.CodeValidationError, "invalid date format: expected YYYY-MM-DD")
	}

	if parsedDate.Weekday() == time.Sunday {
		return &models.AvailabilityResponseDto{
			Date:           cleanDate,
			AvailableSlots: []models.TimeSlotDto{},
		}, nil
	}

	blocks, err := s.repo.GetBlocksByDate(cleanDate)
	if err != nil {
		return nil, fmt.Errorf("could not fetch blocks: %w", err)
	}

	for _, block := range blocks {
		if block.IsFullDay {
			return &models.AvailabilityResponseDto{
				Date:           cleanDate,
				AvailableSlots: []models.TimeSlotDto{},
			}, nil
		}
	}

	targetSlots := getDynamicSlots(deviceType == "general")
	if parsedDate.Weekday() == time.Saturday {
		morningSlots := make([]models.TimeSlotDto, 0, len(targetSlots))
		for _, slot := range targetSlots {
			if !isSaturdayAfternoonSlot(slot.ID) {
				morningSlots = append(morningSlots, slot)
			}
		}
		targetSlots = morningSlots
	}

	// Google Calendar is the single source of truth for availability.
	// The DB is only used to persist client metadata, not to determine slot availability.
	calendarOccupied, err := s.calendarProv.GetOccupiedSlots(cleanDate, targetSlots)
	if err != nil {
		// If Calendar is unreachable, fail loudly so the frontend knows
		return nil, fmt.Errorf("could not verify availability from Calendar Provider: %w", err)
	}

	var leadCutoff time.Time
	if minLeadHours > 0 {
		leadCutoff = time.Now().In(loc).Add(time.Duration(minLeadHours) * time.Hour)
	}

	availableSlots := make([]models.TimeSlotDto, 0, len(targetSlots))
	for _, slot := range targetSlots {
		sCopy := slot // copy
		sCopy.IsAvailable = !calendarOccupied[sCopy.ID]

		startTimeStr, endTimeStr := generateSlotTimes(cleanDate, slot.ID)
		slotStart, err1 := time.Parse(time.RFC3339, startTimeStr)
		slotEnd, err2 := time.Parse(time.RFC3339, endTimeStr)

		if minLeadHours > 0 && err1 == nil && slotStart.Before(leadCutoff) {
			sCopy.IsAvailable = false
		}

		isBlocked := false
		for _, block := range blocks {
			if !block.IsFullDay && block.StartTime != "" && block.EndTime != "" {
				blockStart, err3 := time.Parse(time.RFC3339, fmt.Sprintf("%sT%s:00-03:00", cleanDate, block.StartTime))
				blockEnd, err4 := time.Parse(time.RFC3339, fmt.Sprintf("%sT%s:00-03:00", cleanDate, block.EndTime))

				if err1 == nil && err2 == nil && err3 == nil && err4 == nil {
					if blockStart.Before(slotEnd) && !blockEnd.Before(slotStart) {
						isBlocked = true
						break
					}
				}
			}
		}

		if !isBlocked {
			availableSlots = append(availableSlots, sCopy)
		}
	}

	return &models.AvailabilityResponseDto{
		Date:           cleanDate,
		AvailableSlots: availableSlots,
	}, nil
}

func (s *bookingServiceImpl) CreateBooking(dto *models.BookingCreateDto) (*models.BookingResponseDto, error) {
	cleanDate := extractDate(dto.Date)
	loc := loadArgentinaLocation()

	parsedDate, err := time.ParseInLocation("2006-01-02", cleanDate, loc)
	if err != nil {
		return nil, apperrors.NewBadRequest(apperrors.CodeValidationError, "invalid date format: expected YYYY-MM-DD")
	}

	if parsedDate.Weekday() == time.Sunday {
		return nil, apperrors.NewBadRequest(apperrors.CodeBusinessRule, "workshop is closed on Sundays")
	}

	normalizedSlotID, err := normalizeAndValidateTimeSlotID(dto.TimeSlotID)
	if err != nil {
		return nil, err
	}

	if parsedDate.Weekday() == time.Saturday && isSaturdayAfternoonSlot(normalizedSlotID) {
		return nil, apperrors.NewBadRequest(apperrors.CodeBusinessRule, "workshop is closed on Saturday afternoons after 13:30")
	}

	normalizedPhone := utils.NormalizePhone(dto.Phone)

	booking := &models.Booking{
		FullName:         dto.FullName,
		Phone:            normalizedPhone,
		DeviceType:       dto.DeviceType,
		DeviceBrand:      strings.TrimSpace(dto.DeviceBrand),
		DeviceModel:      strings.TrimSpace(dto.DeviceModel),
		IssueDescription: strings.TrimSpace(dto.IssueDescription),
		Date:             cleanDate,
		TimeSlotID:       normalizedSlotID,
		Notes:            dto.Notes,
		Status:           "pending_confirmation",
	}

	// 1. Save in DB (Locks by UniqueIndex constraint)
	saved, err := s.repo.Save(booking)
	if err != nil {
		if errors.Is(err, repositories.ErrSlotTaken) {
			return nil, fmt.Errorf("conflict: %w", err)
		}
		return nil, err
	}

	// 2. Call Calendar Provider
	eventID, err := s.calendarProv.InsertEvent(saved, normalizedSlotID)
	if err == nil && eventID != "" {
		saved.GoogleEventID = eventID
		_ = s.repo.Update(saved) // Update silently
	}

	return &models.BookingResponseDto{
		Message:   "Booking created successfully",
		BookingID: saved.ID,
		Status:    saved.Status,
	}, nil
}

func (s *bookingServiceImpl) CheckInBooking(bookingID string, dto *models.BookingCheckInDto, staffID string) (*models.WorkOrderResponseDto, error) {
	serialNumber := strings.TrimSpace(dto.SerialNumber)
	if len(serialNumber) < 2 {
		return nil, apperrors.NewBadRequest(apperrors.CodeValidationError, "serialNumber must be at least 2 characters")
	}

	if dto.ClientDni != 0 && !models.ValidateDniOrCuit(dto.ClientDni) {
		return nil, apperrors.NewBadRequest(
			apperrors.CodeValidationError,
			"Invalid DNI or CUIT/CUIL: must be 7 to 9 digits (DNI) or 11 digits without hyphens (CUIT/CUIL)",
		)
	}

	clientEmail := strings.TrimSpace(dto.ClientEmail)
	clientAddress := strings.TrimSpace(dto.ClientAddress)

	// Generate security code before opening the DB transaction so bcrypt does not hold row locks.
	plainCode, hashedCode, err := generateSecurityCode()
	if err != nil {
		return nil, err
	}

	var savedWO models.WorkOrder
	var updatedBooking *models.Booking

	err = config.DB.Transaction(func(tx *gorm.DB) error {
		var booking models.Booking
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&booking, "id = ?", bookingID).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return apperrors.NewNotFound(apperrors.CodeResourceNotFound, "Booking not found")
			}
			return err
		}

		if booking.Type == "block" {
			return apperrors.NewBadRequest(apperrors.CodeBusinessRule, "Cannot check in a schedule block")
		}
		if (booking.WorkOrderID != nil && *booking.WorkOrderID != "") || strings.EqualFold(booking.Status, "completed") {
			return apperrors.NewConflict(apperrors.CodeConflict, "Booking already checked in")
		}
		if strings.EqualFold(booking.Status, "cancelled") || strings.EqualFold(booking.Status, "expired") {
			return apperrors.NewConflict(apperrors.CodeConflict, "Cannot check in a cancelled or expired booking")
		}

		normalizedPhone := utils.NormalizePhone(booking.Phone)
		last10 := utils.PhoneLast10Digits(normalizedPhone)

		var existingUser models.User
		userQuery := tx.Model(&models.User{})
		if len(last10) == 10 {
			userQuery = userQuery.Where("phone_number = ? OR phone_number = ? OR phone_number LIKE ?", normalizedPhone, booking.Phone, "%"+last10)
		} else {
			userQuery = userQuery.Where("phone_number = ? OR phone_number = ?", normalizedPhone, booking.Phone)
		}

		userErr := userQuery.First(&existingUser).Error
		if userErr != nil && !errors.Is(userErr, gorm.ErrRecordNotFound) {
			return userErr
		}

		var clientIDPtr *string
		clientName := booking.FullName
		clientDni := dto.ClientDni
		clientPhone := normalizedPhone
		if clientPhone == "" {
			clientPhone = booking.Phone
		}

		if userErr == nil {
			uid := existingUser.ID.String()
			clientIDPtr = &uid
			clientName = existingUser.Name
			clientDni = existingUser.Dni
			clientPhone = existingUser.PhoneNumber
		} else if dto.ClientDni != 0 && clientEmail != "" {
			var emailCount int64
			if err := tx.Model(&models.User{}).Where("email = ?", clientEmail).Count(&emailCount).Error; err != nil {
				return err
			}
			if emailCount > 0 {
				return apperrors.NewConflict(apperrors.CodeAuthEmailExists, "Email already registered")
			}

			var dniCount int64
			if err := tx.Model(&models.User{}).Where("dni = ?", dto.ClientDni).Count(&dniCount).Error; err != nil {
				return err
			}
			if dniCount > 0 {
				return apperrors.NewConflict(apperrors.CodeConflict, "DNI or CUIT/CUIL is already registered")
			}

			var clientRole models.Role
			if err := tx.Where("UPPER(TRIM(name)) IN ?", []string{models.RoleClient, "CLIENT"}).First(&clientRole).Error; err != nil {
				return fmt.Errorf("client role %s not configured: %w", models.RoleClient, err)
			}

			newUser := &models.User{
				Name:        booking.FullName,
				Dni:         dto.ClientDni,
				Address:     clientAddress,
				PhoneNumber: clientPhone,
				Email:       clientEmail,
			}
			if err := tx.Create(newUser).Error; err != nil {
				return err
			}
			if err := tx.Create(&models.UserRole{UserID: newUser.ID, RoleID: clientRole.ID}).Error; err != nil {
				return err
			}

			uid := newUser.ID.String()
			clientIDPtr = &uid
			clientName = newUser.Name
			clientDni = newUser.Dni
			clientPhone = newUser.PhoneNumber
		}

		deviceType := firstNonEmpty(dto.DeviceType, booking.DeviceType, "general")
		deviceBrand := firstNonEmpty(dto.DeviceBrand, booking.DeviceBrand, "Genérico")
		deviceModel := firstNonEmpty(dto.DeviceModel, booking.DeviceModel, "A confirmar")

		var device models.Device
		deviceErr := tx.Where("serial_number = ?", serialNumber).First(&device).Error
		if deviceErr != nil && !errors.Is(deviceErr, gorm.ErrRecordNotFound) {
			return deviceErr
		}
		if errors.Is(deviceErr, gorm.ErrRecordNotFound) {
			device = models.Device{
				Type:         deviceType,
				Brand:        deviceBrand,
				Model:        deviceModel,
				SerialNumber: serialNumber,
				UserID:       clientIDPtr,
				UserName:     clientName,
				UserDni:      clientDni,
				UserPhone:    clientPhone,
			}
			if err := tx.Create(&device).Error; err != nil {
				return err
			}
		} else if device.UserID == nil && clientIDPtr != nil {
			device.UserID = clientIDPtr
			device.UserName = clientName
			device.UserDni = clientDni
			device.UserPhone = clientPhone
			if err := tx.Save(&device).Error; err != nil {
				return err
			}
		}

		issueDesc := firstNonEmpty(dto.IssueDescription, booking.IssueDescription, booking.Notes, "Revisión técnica")
		notes := mergeNotes(booking.Notes, dto.Notes)

		var staffPtr *string
		if trimmedStaff := strings.TrimSpace(staffID); trimmedStaff != "" {
			staffPtr = &trimmedStaff
		}

		deviceID := device.ID
		wo := &models.WorkOrder{
			ClientID:             clientIDPtr,
			DeviceID:             &deviceID,
			StaffID:              staffPtr,
			SecurityCodeHash:     hashedCode,
			ClientNameSnapshot:   clientName,
			ClientDniSnapshot:    clientDni,
			ClientPhoneSnapshot:  clientPhone,
			DeviceBrandSnapshot:  device.Brand,
			DeviceModelSnapshot:  device.Model,
			DeviceSerialSnapshot: device.SerialNumber,
			IssueDescription:     issueDesc,
			Notes:                notes,
			RepairStatus:         models.StatusReceived,
		}
		if err := tx.Create(wo).Error; err != nil {
			return err
		}

		if err := tx.Model(&models.Booking{}).Where("id = ?", booking.ID).Updates(map[string]interface{}{
			"status":        "completed",
			"work_order_id": wo.ID,
		}).Error; err != nil {
			return err
		}

		booking.Status = "completed"
		updatedBooking = &booking

		return tx.Preload("Client").Preload("Device").Preload("Staff").First(&savedWO, "id = ?", wo.ID).Error
	})
	if err != nil {
		return nil, err
	}

	if updatedBooking != nil && updatedBooking.GoogleEventID != "" {
		_ = s.calendarProv.UpdateEventStatus(updatedBooking)
	}

	res := toWorkOrderResponseDto(&savedWO)
	res.SecurityCode = plainCode
	return res, nil
}

func (s *bookingServiceImpl) GetBookingsByDate(date string) ([]models.Booking, error) {
	cleanDate := extractDate(date)
	return s.repo.GetBookingsByDate(cleanDate)
}

func (s *bookingServiceImpl) UpdateBookingStatus(id string, dto *models.UpdateBookingStatusDto) error {
	booking, err := s.repo.FindByID(id)
	if err != nil {
		return err
	}

	err = s.repo.UpdateStatus(id, dto.Status)
	if err != nil {
		return err
	}

	booking.Status = dto.Status
	if booking.GoogleEventID != "" {
		_ = s.calendarProv.UpdateEventStatus(booking)
	}

	return nil
}

func (s *bookingServiceImpl) UpdateBotStatus(id string, dto *models.UpdateBotStatusDto) error {
	if dto.BotActive == nil {
		return errors.New("botActive field is required")
	}
	return s.repo.UpdateBotStatus(id, *dto.BotActive)
}

func (s *bookingServiceImpl) DeleteBooking(id string) error {
	booking, err := s.repo.FindByID(id)
	if err != nil {
		return err
	}

	err = s.repo.Delete(id)
	if err != nil {
		return err
	}

	if booking.GoogleEventID != "" {
		_ = s.calendarProv.DeleteEvent(booking.GoogleEventID)
	}

	return nil
}

func (s *bookingServiceImpl) ListBlocks() ([]models.BlockResponseDto, error) {
	today := time.Now().Format("2006-01-02")
	blocks, err := s.repo.GetBlocksByDateRange(today)
	if err != nil {
		return nil, err
	}

	var response = make([]models.BlockResponseDto, 0)
	for _, b := range blocks {
		response = append(response, models.BlockResponseDto{
			ID:        b.ID,
			Date:      extractDate(b.Date),
			IsFullDay: b.IsFullDay,
			StartTime: b.StartTime,
			EndTime:   b.EndTime,
			Reason:    b.Notes,
			CreatedAt: b.CreatedAt.Format(time.RFC3339),
		})
	}

	return response, nil
}

func (s *bookingServiceImpl) CreateBlock(dto *models.BlockCreateDto) (*models.BlockResponseDto, error) {
	cleanDate := extractDate(dto.Date)

	blockID := uuid.New().String()

	block := &models.Booking{
		ID:         blockID,
		FullName:   "BLOCK",
		Phone:      "-",
		DeviceType: "-",
		Date:       cleanDate,
		TimeSlotID: "BLOCK-" + blockID,
		Notes:      dto.Reason,
		Status:     "confirmed",
		BotActive:  false,
		Type:       "block",
		IsFullDay:  dto.IsFullDay,
		StartTime:  dto.StartTime,
		EndTime:    dto.EndTime,
	}

	saved, err := s.repo.Save(block)
	if err != nil {
		return nil, err
	}

	return &models.BlockResponseDto{
		ID:        saved.ID,
		Date:      saved.Date,
		IsFullDay: saved.IsFullDay,
		StartTime: saved.StartTime,
		EndTime:   saved.EndTime,
		Reason:    saved.Notes,
		CreatedAt: saved.CreatedAt.Format(time.RFC3339),
	}, nil
}

func (s *bookingServiceImpl) DeleteBlock(id string) error {
	booking, err := s.repo.FindByID(id)
	if err != nil {
		return err
	}
	if booking.Type != "block" {
		return errors.New("cannot delete a regular booking from block endpoint")
	}

	return s.repo.Delete(id)
}

func (s *bookingServiceImpl) GetClientByPhone(phone string) (*models.User, error) {
	phone = utils.NormalizePhone(phone)

	user, err := s.userRepo.FindByPhone(phone)
	if err != nil {
		return nil, err
	}
	if user != nil {
		return user, nil
	}

	booking, err := s.repo.GetLatestBookingByPhone(phone)
	if err == nil && booking != nil {
		return &models.User{
			Name:        booking.FullName,
			PhoneNumber: booking.Phone,
		}, nil
	}

	return nil, errors.New("client not found")
}

func (s *bookingServiceImpl) GetBotContext(phone string) (*models.BotClientContextDto, error) {
	normalizedPhone := utils.NormalizePhone(phone)
	if len(normalizedPhone) < 6 {
		return nil, apperrors.NewBadRequest(apperrors.CodeValidationError, "phone must contain at least 6 digits")
	}

	user, err := s.userRepo.FindByPhone(normalizedPhone)
	if err != nil {
		return nil, err
	}

	var clientDto *models.UserResponseDto
	clientID := ""
	if user != nil {
		clientDto = user.ToResponseDto()
		clientID = user.ID.String()
	}

	last10 := utils.PhoneLast10Digits(normalizedPhone)

	orders, err := s.workOrderRepo.FindActiveByClientOrPhone(clientID, normalizedPhone, last10, 5)
	if err != nil {
		return nil, err
	}

	activeWorkOrders := make([]models.WorkOrderSummaryDto, 0, len(orders))
	for i := range orders {
		activeWorkOrders = append(activeWorkOrders, *toWorkOrderSummaryDto(&orders[i]))
	}

	todayAR := time.Now().In(loadArgentinaLocation()).Format("2006-01-02")
	upcomingBookings, err := s.repo.FindUpcomingByPhone(normalizedPhone, last10, todayAR, 5)
	if err != nil {
		return nil, err
	}
	if upcomingBookings == nil {
		upcomingBookings = make([]models.Booking, 0)
	}

	return &models.BotClientContextDto{
		Phone:            normalizedPhone,
		Client:           clientDto,
		ActiveWorkOrders: activeWorkOrders,
		UpcomingBookings: upcomingBookings,
	}, nil
}

func extractDate(input string) string {
	if len(input) > 10 {
		return input[:10] // Extract YYYY-MM-DD from YYYY-MM-DDTHH:MM:SSZ
	}
	return input
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if trimmed := strings.TrimSpace(v); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func mergeNotes(existing, incoming string) string {
	base := strings.TrimSpace(existing)
	extra := strings.TrimSpace(incoming)
	if extra == "" {
		return base
	}
	if base == "" || base == extra {
		return extra
	}
	return base + "\n" + extra
}

func loadArgentinaLocation() *time.Location {
	loc, err := time.LoadLocation("America/Argentina/Buenos_Aires")
	if err != nil {
		return time.FixedZone("ART", -3*3600)
	}
	return loc
}

func normalizeAndValidateTimeSlotID(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if hhmmRegex.MatchString(trimmed) {
		trimmed = "slot_" + strings.ReplaceAll(trimmed, ":", "")
	}
	if !slotIDRegex.MatchString(trimmed) {
		return "", apperrors.NewBadRequest(
			apperrors.CodeValidationError,
			"invalid timeSlotId format: expected slot_HHMM or HH:MM",
		)
	}
	return trimmed, nil
}

func isSaturdayAfternoonSlot(timeSlotID string) bool {
	if len(timeSlotID) < 9 || !strings.HasPrefix(timeSlotID, "slot_") {
		return false
	}
	hour, err1 := strconv.Atoi(timeSlotID[5:7])
	minute, err2 := strconv.Atoi(timeSlotID[7:9])
	if err1 != nil || err2 != nil {
		return false
	}
	return hour > 13 || (hour == 13 && minute >= 30)
}

// generateSlotTimes parses slot_HHMM and returns RFC3339 start and end strings (30 min duration)
func generateSlotTimes(date string, timeSlotID string) (string, string) {
	if !strings.HasPrefix(timeSlotID, "slot_") || len(timeSlotID) < 9 {
		// Fallback for custom blocks
		if strings.HasPrefix(timeSlotID, "BLOCK-") {
			return fmt.Sprintf("%sT00:00:00-03:00", date), fmt.Sprintf("%sT00:00:00-03:00", date)
		}
		return fmt.Sprintf("%sT10:00:00-03:00", date), fmt.Sprintf("%sT10:30:00-03:00", date)
	}

	hourStr := timeSlotID[5:7]
	minStr := timeSlotID[7:9]
	
	startHour := fmt.Sprintf("%s:%s:00", hourStr, minStr)
	t, _ := time.Parse("15:04:05", startHour)
	endT := t.Add(30 * time.Minute)
	endHour := endT.Format("15:04:05")

	startTimeStr := fmt.Sprintf("%sT%s-03:00", date, startHour)
	endTimeStr := fmt.Sprintf("%sT%s-03:00", date, endHour)

	return startTimeStr, endTimeStr
}

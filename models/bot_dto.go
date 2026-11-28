package models

// BotClientContextDto consolidates client profile, active work orders, and upcoming bookings for Vicki Bot.
type BotClientContextDto struct {
	Phone            string                `json:"phone"`
	Client           *UserResponseDto      `json:"client"`
	ActiveWorkOrders []WorkOrderSummaryDto `json:"activeWorkOrders"`
	UpcomingBookings []Booking             `json:"upcomingBookings"`
}


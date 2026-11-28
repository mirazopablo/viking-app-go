package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Booking represents an appointment in the system and Google Calendar.
type Booking struct {
	ID               string    `gorm:"type:uuid;primary_key;" json:"id"`
	FullName         string    `gorm:"type:varchar(255);not null" json:"fullName"`
	Phone            string    `gorm:"type:varchar(50);not null" json:"phone"`
	DeviceType       string    `gorm:"type:varchar(100);not null" json:"deviceType"`
	DeviceBrand      string    `gorm:"type:varchar(100)" json:"deviceBrand,omitempty"`
	DeviceModel      string    `gorm:"type:varchar(150)" json:"deviceModel,omitempty"`
	IssueDescription string    `gorm:"type:text" json:"issueDescription,omitempty"`
	WorkOrderID      *string   `gorm:"type:uuid;index" json:"workOrderId,omitempty"`
	Date             string    `gorm:"type:date;not null;index:idx_booking_date_timeslot" json:"date"`
	TimeSlotID       string    `gorm:"type:varchar(50);not null;index:idx_booking_date_timeslot" json:"timeSlotId"`
	Notes            string    `gorm:"type:text" json:"notes"`
	GoogleEventID    string    `gorm:"type:varchar(255)" json:"googleEventId"`
	Status           string    `gorm:"type:varchar(50);not null;default:'pending_confirmation'" json:"status"`
	BotActive        bool      `gorm:"type:boolean;not null;default:true" json:"botActive"`
	Type             string    `gorm:"type:varchar(50);not null;default:'booking'" json:"type"`
	IsFullDay        bool      `gorm:"type:boolean;default:false" json:"isFullDay"`
	StartTime        string    `gorm:"type:varchar(10)" json:"startTime"`
	EndTime          string    `gorm:"type:varchar(10)" json:"endTime"`
	CreatedAt        time.Time `json:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt"`
}

// BeforeCreate hook to set UUID prior to database insertion.
func (b *Booking) BeforeCreate(tx *gorm.DB) (err error) {
	if b.ID == "" {
		b.ID = uuid.New().String()
	}
	return
}

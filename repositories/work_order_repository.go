package repositories

import (
	"errors"
	"fmt"
	"strings"

	"github.com/mirazopablo/viking-app-go/config"
	"github.com/mirazopablo/viking-app-go/models"
	"gorm.io/gorm"
)

// WorkOrderRepository defines data store interactions for repair jobs.
type WorkOrderRepository interface {
	Save(wo *models.WorkOrder) (*models.WorkOrder, error)
	FindByID(id string) (*models.WorkOrder, error)
	FindAll() ([]models.WorkOrder, error)
	Search(staffId string, clientDni string, deviceSerialNumber string, query string) ([]models.WorkOrder, error)
	FindByClientDNI(clientDni int64) ([]models.WorkOrder, error)
	FindActiveByClientOrPhone(clientID string, normalizedPhone string, phoneLast10 string, limit int) ([]models.WorkOrder, error)
	Update(wo *models.WorkOrder) (*models.WorkOrder, error)
	Delete(id string) error
}

type workOrderRepositoryImpl struct {
	db *gorm.DB
}

// NewWorkOrderRepository instantiates a new WorkOrderRepository with GORM.
func NewWorkOrderRepository() WorkOrderRepository {
	return &workOrderRepositoryImpl{db: config.DB}
}

func (r *workOrderRepositoryImpl) Save(wo *models.WorkOrder) (*models.WorkOrder, error) {
	err := r.db.Create(wo).Error
	if err != nil {
		return nil, err
	}
	return r.FindByID(wo.ID)
}

func (r *workOrderRepositoryImpl) FindByID(id string) (*models.WorkOrder, error) {
	var wo models.WorkOrder
	err := r.db.Preload("Client").Preload("Device").Preload("Staff").First(&wo, "id = ?", id).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, gorm.ErrRecordNotFound
		}
		return nil, err
	}
	return &wo, nil
}

func (r *workOrderRepositoryImpl) FindAll() ([]models.WorkOrder, error) {
	var orders []models.WorkOrder
	err := r.db.Preload("Client").Preload("Device").Preload("Staff").Find(&orders).Error
	return orders, err
}

func (r *workOrderRepositoryImpl) Search(staffId string, clientDni string, deviceSerialNumber string, query string) ([]models.WorkOrder, error) {
	var orders []models.WorkOrder
	queryBuilder := r.db.Preload("Client").Preload("Device").Preload("Staff").
		Joins("LEFT JOIN users AS client_user ON client_user.id = work_orders.client_id").
		Joins("LEFT JOIN devices ON devices.id = work_orders.device_id")

	if staffId != "" {
		queryBuilder = queryBuilder.Where("work_orders.staff_id = ?", staffId)
	}
	if clientDni != "" {
		queryBuilder = queryBuilder.Where("CAST(work_orders.client_dni_snapshot AS TEXT) ILIKE ? OR CAST(client_user.dni AS TEXT) ILIKE ?", "%"+clientDni+"%", "%"+clientDni+"%")
	}
	if deviceSerialNumber != "" {
		queryBuilder = queryBuilder.Where("work_orders.device_serial_snapshot ILIKE ? OR devices.serial_number ILIKE ?", "%"+deviceSerialNumber+"%", "%"+deviceSerialNumber+"%")
	}
	if query != "" {
		lowerQ := strings.ToLower(strings.TrimSpace(query))
		// Ignore control mode strings / field selectors from frontend
		if lowerQ != "all" && !strings.HasPrefix(lowerQ, "by-") && lowerQ != "clientdni" && lowerQ != "deviceserialnumber" && lowerQ != "staffid" {
			q := "%" + lowerQ + "%"
			queryBuilder = queryBuilder.Where(
				"LOWER(work_orders.issue_description) LIKE ? OR LOWER(work_orders.notes) LIKE ? OR LOWER(work_orders.device_brand_snapshot) LIKE ? OR LOWER(devices.brand) LIKE ? OR LOWER(work_orders.device_model_snapshot) LIKE ? OR LOWER(devices.model) LIKE ? OR LOWER(work_orders.device_serial_snapshot) LIKE ? OR LOWER(devices.serial_number) LIKE ? OR LOWER(work_orders.client_name_snapshot) LIKE ? OR LOWER(client_user.name) LIKE ? OR CAST(work_orders.client_dni_snapshot AS TEXT) LIKE ? OR CAST(client_user.dni AS TEXT) LIKE ?",
				q, q, q, q, q, q, q, q, q, q, q, q,
			)
		}
	}

	err := queryBuilder.Order("work_orders.created_at DESC").Find(&orders).Error
	return orders, err
}

func (r *workOrderRepositoryImpl) Update(wo *models.WorkOrder) (*models.WorkOrder, error) {
	err := r.db.Save(wo).Error
	if err != nil {
		return nil, err
	}
	return r.FindByID(wo.ID)
}

func (r *workOrderRepositoryImpl) Delete(id string) error {
	result := r.db.Delete(&models.WorkOrder{}, "id = ?", id)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return fmt.Errorf("work order not found")
	}
	return nil
}

func (r *workOrderRepositoryImpl) FindByClientDNI(clientDni int64) ([]models.WorkOrder, error) {
	var orders []models.WorkOrder
	err := r.db.Preload("Client").Preload("Device").Preload("Staff").
		Joins("LEFT JOIN users AS client_user ON client_user.id = work_orders.client_id").
		Where("work_orders.client_dni_snapshot = ? OR client_user.dni = ?", clientDni, clientDni).
		Order("work_orders.created_at DESC").
		Find(&orders).Error
	return orders, err
}

func (r *workOrderRepositoryImpl) FindActiveByClientOrPhone(clientID string, normalizedPhone string, phoneLast10 string, limit int) ([]models.WorkOrder, error) {
	var orders []models.WorkOrder
	queryBuilder := r.db.Preload("Client").Preload("Device").
		Where("work_orders.repair_status != ?", models.StatusWithdrawn)

	switch {
	case clientID != "" && len(phoneLast10) == 10:
		queryBuilder = queryBuilder.Where(
			"(work_orders.client_id = ? OR work_orders.client_phone_snapshot LIKE ?)",
			clientID, "%"+phoneLast10,
		)
	case clientID != "" && normalizedPhone != "":
		queryBuilder = queryBuilder.Where(
			"(work_orders.client_id = ? OR work_orders.client_phone_snapshot = ?)",
			clientID, normalizedPhone,
		)
	case clientID != "":
		queryBuilder = queryBuilder.Where("work_orders.client_id = ?", clientID)
	case len(phoneLast10) == 10:
		queryBuilder = queryBuilder.Where("work_orders.client_phone_snapshot LIKE ?", "%"+phoneLast10)
	case normalizedPhone != "":
		queryBuilder = queryBuilder.Where("work_orders.client_phone_snapshot = ?", normalizedPhone)
	default:
		return []models.WorkOrder{}, nil
	}

	if limit <= 0 {
		limit = 5
	}

	err := queryBuilder.Order("work_orders.created_at DESC").Limit(limit).Find(&orders).Error
	return orders, err
}

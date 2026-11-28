package services

import (
	"errors"
	"log"
	"strings"

	"github.com/google/uuid"
	"github.com/mirazopablo/viking-app-go/apperrors"
	"github.com/mirazopablo/viking-app-go/models"
	"github.com/mirazopablo/viking-app-go/repositories"
	"github.com/mirazopablo/viking-app-go/utils"
	"golang.org/x/crypto/bcrypt"
)

var (
	ErrUserNotFound      = errors.New("user not found")
	ErrEmailAlreadyTaken = errors.New("email address is already registered")
	ErrDniAlreadyTaken   = errors.New("dni or cuit/cuil is already registered")
	ErrInvalidDniFormat  = errors.New("dni must be between 7 and 9 digits or 11 digits for cuit/cuil")
	ErrInvalidCreds      = errors.New("invalid email or password")
	ErrPasswordRequired  = errors.New("password is required for non-client roles")
)

type UserService interface {
	RegisterUser(req *models.RegisterDto) (*models.UserResponseDto, error)
	LoginUser(req *models.LoginUserDto) (*models.LoginResponseDto, error)
	ValidateTokenString(tokenString string) bool
	GetAllUsers(page, limit int) (*models.PaginatedResponse[models.UserResponseDto], error)
	SearchUsers(id, dni, name, email, phone, query string, page, limit int) (*models.PaginatedResponse[models.UserResponseDto], error)
	AutocompleteUsers(query string, limit int) ([]models.UserAutocompleteDto, error)
	GetUserByID(id string) (*models.UserResponseDto, error)
	UpdateUser(id string, req *models.UpdateUserDto) (*models.UserResponseDto, error)
	DeleteUser(id string) error
}

type userServiceImpl struct {
	userRepo repositories.UserRepository
	roleRepo repositories.RoleRepository
	jwtSvc   JWTService
}

func NewUserService(userRepo repositories.UserRepository, roleRepo repositories.RoleRepository, jwtSvc JWTService) UserService {
	return &userServiceImpl{
		userRepo: userRepo,
		roleRepo: roleRepo,
		jwtSvc:   jwtSvc,
	}
}

func (s *userServiceImpl) RegisterUser(req *models.RegisterDto) (*models.UserResponseDto, error) {
	if !models.ValidateDniOrCuit(req.Dni) {
		return nil, apperrors.NewBadRequest(apperrors.CodeValidationError, "Invalid DNI or CUIT/CUIL: must be 7 to 9 digits (DNI) or 11 digits without hyphens (CUIT/CUIL)").WithInternal(ErrInvalidDniFormat)
	}

	existing, err := s.userRepo.FindByEmail(req.Email)
	if err != nil {
		log.Printf("[services/user_service.go] [RegisterUser] Database error querying email: %v", err)
		return nil, err
	}
	if existing != nil {
		return nil, apperrors.NewConflict(apperrors.CodeAuthEmailExists, "Email already registered").WithInternal(ErrEmailAlreadyTaken)
	}

	existingDni, err := s.userRepo.FindByDNI(req.Dni)
	if err != nil {
		log.Printf("[services/user_service.go] [RegisterUser] Database error querying DNI: %v", err)
		return nil, err
	}
	if existingDni != nil {
		return nil, apperrors.NewConflict(apperrors.CodeConflict, "DNI or CUIT/CUIL is already registered").WithInternal(ErrDniAlreadyTaken)
	}

	role, err := s.roleRepo.FindByID(req.RoleID.String())
	if err != nil {
		return nil, err
	}
	if role == nil {
		return nil, apperrors.NewBadRequest(apperrors.CodeBusinessRule, "Invalid role specified")
	}

	desc := strings.ToUpper(strings.TrimSpace(role.Name))
	isClientRole := desc == models.RoleClient || desc == "CLIENT"

	if !isClientRole && strings.TrimSpace(req.Password) == "" {
		return nil, apperrors.NewBadRequest(apperrors.CodeValidationError, "Password is required for non-client roles").WithInternal(ErrPasswordRequired)
	}

	var passwordPtr *string
	if strings.TrimSpace(req.Password) != "" {
		hashedPassword, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			return nil, err
		}
		hashedStr := string(hashedPassword)
		passwordPtr = &hashedStr
	}

	var secondaryPhonePtr *string
	if req.SecondaryPhoneNumber != nil && strings.TrimSpace(*req.SecondaryPhoneNumber) != "" {
		normalizedSecondary := utils.NormalizePhone(*req.SecondaryPhoneNumber)
		secondaryPhonePtr = &normalizedSecondary
	}

	user := &models.User{
		Name:                 req.Name,
		Dni:                  req.Dni,
		Address:              req.Address,
		PhoneNumber:          utils.NormalizePhone(req.PhoneNumber),
		SecondaryPhoneNumber: secondaryPhonePtr,
		Email:                req.Email,
		Password:             passwordPtr,
	}

	if err := s.userRepo.CreateWithRole(user, req.RoleID); err != nil {
		log.Printf("[services/user_service.go] [RegisterUser] Database error creating user: %v", err)
		return nil, err
	}

	return user.ToResponseDto(), nil
}

func (s *userServiceImpl) LoginUser(req *models.LoginUserDto) (*models.LoginResponseDto, error) {
	user, err := s.userRepo.FindByEmail(req.Email)
	if err != nil {
		log.Printf("[services/user_service.go] [LoginUser] Database error querying email: %v", err)
		return nil, err
	}
	if user == nil || user.Password == nil || strings.TrimSpace(*user.Password) == "" {
		return nil, apperrors.NewUnauthorized(apperrors.CodeAuthInvalidCredentials, "Invalid email or password").WithInternal(ErrInvalidCreds)
	}

	err = bcrypt.CompareHashAndPassword([]byte(*user.Password), []byte(req.Password))
	if err != nil {
		return nil, apperrors.NewUnauthorized(apperrors.CodeAuthInvalidCredentials, "Invalid email or password").WithInternal(ErrInvalidCreds)
	}

	primaryRoleID := user.GetPrimaryRoleID()
	if primaryRoleID == uuid.Nil {
		return nil, apperrors.NewUnauthorized(apperrors.CodeAuthInvalidCredentials, "Invalid email or password").WithInternal(ErrInvalidCreds)
	}

	primaryRoleName := user.GetPrimaryRoleName()

	token, err := s.jwtSvc.GenerateToken(user.ID.String(), primaryRoleID.String(), primaryRoleName)
	if err != nil {
		return nil, err
	}

	return &models.LoginResponseDto{
		Token: token,
		Type:  "Bearer",
		User:  user.ToResponseDto(),
	}, nil
}

func (s *userServiceImpl) ValidateTokenString(tokenString string) bool {
	_, err := s.jwtSvc.ValidateToken(tokenString)
	return err == nil
}

func (s *userServiceImpl) GetAllUsers(page, limit int) (*models.PaginatedResponse[models.UserResponseDto], error) {
	users, total, err := s.userRepo.FindAll(page, limit)
	if err != nil {
		log.Printf("[services/user_service.go] [GetAllUsers] Database error getting users: %v", err)
		return nil, err
	}

	var res = make([]models.UserResponseDto, 0, len(users))
	for _, u := range users {
		res = append(res, *u.ToResponseDto())
	}
	
	return &models.PaginatedResponse[models.UserResponseDto]{
		Data:  res,
		Total: total,
		Page:  page,
		Limit: limit,
	}, nil
}

func (s *userServiceImpl) SearchUsers(id, dni, name, email, phone, query string, page, limit int) (*models.PaginatedResponse[models.UserResponseDto], error) {
	users, total, err := s.userRepo.Search(id, dni, name, email, phone, query, page, limit)
	if err != nil {
		log.Printf("[services/user_service.go] [SearchUsers] Database error searching users: %v", err)
		return nil, err
	}

	var res = make([]models.UserResponseDto, 0, len(users))
	for _, u := range users {
		res = append(res, *u.ToResponseDto())
	}
	
	return &models.PaginatedResponse[models.UserResponseDto]{
		Data:  res,
		Total: total,
		Page:  page,
		Limit: limit,
	}, nil
}

func (s *userServiceImpl) AutocompleteUsers(query string, limit int) ([]models.UserAutocompleteDto, error) {
	users, _, err := s.userRepo.Search("", "", "", "", "", query, 1, limit)
	if err != nil {
		return nil, err
	}

	var res = make([]models.UserAutocompleteDto, 0, len(users))
	for _, u := range users {
		res = append(res, *u.ToAutocompleteDto())
	}
	return res, nil
}

func (s *userServiceImpl) GetUserByID(id string) (*models.UserResponseDto, error) {
	user, err := s.userRepo.FindByID(id)
	if err != nil {
		log.Printf("[services/user_service.go] [GetUserByID] Database error finding user: %v", err)
		return nil, err
	}
	if user == nil {
		return nil, ErrUserNotFound
	}
	return user.ToResponseDto(), nil
}

func (s *userServiceImpl) UpdateUser(id string, req *models.UpdateUserDto) (*models.UserResponseDto, error) {
	user, err := s.userRepo.FindByID(id)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrUserNotFound
	}

	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		user.Name = strings.TrimSpace(*req.Name)
	}

	if req.Dni != nil && *req.Dni > 0 {
		if !models.ValidateDniOrCuit(*req.Dni) {
			return nil, apperrors.NewBadRequest(apperrors.CodeValidationError, "Invalid DNI or CUIT/CUIL: must be 7 to 9 digits (DNI) or 11 digits without hyphens (CUIT/CUIL)").WithInternal(ErrInvalidDniFormat)
		}
		if *req.Dni != user.Dni {
			existingDni, err := s.userRepo.FindByDNI(*req.Dni)
			if err != nil {
				log.Printf("[services/user_service.go] [UpdateUser] Database error querying DNI: %v", err)
				return nil, err
			}
			if existingDni != nil && existingDni.ID != user.ID {
				return nil, apperrors.NewConflict(apperrors.CodeConflict, "DNI or CUIT/CUIL is already registered by another user").WithInternal(ErrDniAlreadyTaken)
			}
			user.Dni = *req.Dni
		}
	}

	if req.Address != nil {
		user.Address = *req.Address
	}
	if req.PhoneNumber != nil && strings.TrimSpace(*req.PhoneNumber) != "" {
		user.PhoneNumber = utils.NormalizePhone(*req.PhoneNumber)
	}
	if req.SecondaryPhoneNumber != nil {
		if strings.TrimSpace(*req.SecondaryPhoneNumber) != "" {
			normalizedSecondary := utils.NormalizePhone(*req.SecondaryPhoneNumber)
			user.SecondaryPhoneNumber = &normalizedSecondary
		} else {
			user.SecondaryPhoneNumber = req.SecondaryPhoneNumber
		}
	}

	if req.Password != nil && strings.TrimSpace(*req.Password) != "" {
		hashed, err := bcrypt.GenerateFromPassword([]byte(*req.Password), bcrypt.DefaultCost)
		if err != nil {
			return nil, err
		}
		hashedStr := string(hashed)
		user.Password = &hashedStr
	}

	if req.RoleID != nil && *req.RoleID != uuid.Nil {
		role, err := s.roleRepo.FindByID(req.RoleID.String())
		if err != nil {
			return nil, err
		}
		if role == nil {
			return nil, apperrors.NewBadRequest(apperrors.CodeBusinessRule, "Invalid role specified")
		}
		if err := s.userRepo.UpdateWithRole(user, *req.RoleID); err != nil {
			log.Printf("[services/user_service.go] [UpdateUser] Database error updating user with role: %v", err)
			return nil, err
		}
	} else {
		if err := s.userRepo.Update(user); err != nil {
			log.Printf("[services/user_service.go] [UpdateUser] Database error updating user: %v", err)
			return nil, err
		}
	}

	// Reload user to ensure roles and updated fields are populated in response
	updatedUser, err := s.userRepo.FindByID(id)
	if err == nil && updatedUser != nil {
		return updatedUser.ToResponseDto(), nil
	}
	return user.ToResponseDto(), nil
}

func (s *userServiceImpl) DeleteUser(id string) error {
	err := s.userRepo.Delete(id)
	if err != nil {
		log.Printf("[services/user_service.go] [DeleteUser] Database error deleting user: %v", err)
	}
	return err
}

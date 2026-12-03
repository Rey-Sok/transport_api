package models

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

// JSONB maps a PostgreSQL JSONB column.
type JSONB json.RawMessage

func (j JSONB) Value() (driver.Value, error) {
	if len(j) == 0 {
		return nil, nil
	}
	return string(j), nil
}

func (j *JSONB) Scan(src interface{}) error {
	switch v := src.(type) {
	case nil:
		*j = nil
	case []byte:
		*j = append((*j)[0:0], v...)
	case string:
		*j = JSONB(v)
	default:
		return errors.New("models: cannot scan value into JSONB")
	}
	return nil
}

func (j JSONB) MarshalJSON() ([]byte, error) {
	if len(j) == 0 {
		return []byte("null"), nil
	}
	return []byte(j), nil
}

func (j *JSONB) UnmarshalJSON(b []byte) error {
	*j = append((*j)[0:0], b...)
	return nil
}

// Notes:
//  - Nullable columns are pointers.
//  - NUMERIC -> float64 except payment amounts, which use decimal.Decimal.
//  - INTERVAL -> string (PostgreSQL text form, e.g. "02:30:00").
//  - CITEXT -> string.

// ======================= Auth / Users =======================

type Passenger struct {
	PassengerID    int           `gorm:"column:passenger_id;primaryKey;autoIncrement" json:"passenger_id"`
	FirstName      string        `gorm:"column:first_name" json:"first_name"`
	LastName       string        `gorm:"column:last_name" json:"last_name"`
	Gender         *Gender       `gorm:"column:gender" json:"gender,omitempty"`
	Nationality    *string       `gorm:"column:nationality" json:"nationality,omitempty"`
	Email          string        `gorm:"column:email;uniqueIndex" json:"email"`
	PasswordHash   *string       `gorm:"column:password_hash" json:"-"`
	PhoneNumber    *string       `gorm:"column:phone_number" json:"phone_number,omitempty"`
	DateOfBirth    *time.Time    `gorm:"column:date_of_birth" json:"date_of_birth,omitempty"`
	AuthProvider   AuthProvider  `gorm:"column:auth_provider;default:local" json:"auth_provider"`
	AuthProviderID *string       `gorm:"column:auth_provider_id" json:"auth_provider_id,omitempty"`
	ProfileImage   *string       `gorm:"column:profile_image" json:"profile_image,omitempty"`
	Status         AccountStatus `gorm:"column:status;default:active" json:"status"`
	LastLoginAt    *time.Time    `gorm:"column:last_login_at" json:"last_login_at,omitempty"`
	CreatedAt      time.Time     `gorm:"column:created_at;autoCreateTime" json:"created_at"`
	UpdatedAt      time.Time     `gorm:"column:updated_at;autoUpdateTime" json:"updated_at"`
}

func (Passenger) TableName() string { return "passenger" }

type Role struct {
	RoleID      int     `gorm:"column:role_id;primaryKey;autoIncrement" json:"role_id"`
	RoleName    string  `gorm:"column:role_name;uniqueIndex" json:"role_name"`
	Description *string `gorm:"column:description" json:"description,omitempty"`
}

func (Role) TableName() string { return "role" }

type Permission struct {
	PermissionID   int    `gorm:"column:permission_id;primaryKey;autoIncrement" json:"permission_id"`
	PermissionName string `gorm:"column:permission_name;uniqueIndex" json:"permission_name"`
	Module         string `gorm:"column:module" json:"module"`
	Action         string `gorm:"column:action" json:"action"`
}

func (Permission) TableName() string { return "permission" }

type RolePermission struct {
	RoleID       int `gorm:"column:role_id;primaryKey" json:"role_id"`
	PermissionID int `gorm:"column:permission_id;primaryKey" json:"permission_id"`
}

func (RolePermission) TableName() string { return "role_permission" }

type Staff struct {
	StaffID      int           `gorm:"column:staff_id;primaryKey;autoIncrement" json:"staff_id"`
	RoleID       int           `gorm:"column:role_id;index" json:"role_id"`
	FirstName    string        `gorm:"column:first_name" json:"first_name"`
	LastName     string        `gorm:"column:last_name" json:"last_name"`
	Email        string        `gorm:"column:email;uniqueIndex" json:"email"`
	PasswordHash string        `gorm:"column:password_hash" json:"-"`
	AuthVersion  int64         `gorm:"column:auth_version" json:"-"`
	PhoneNumber  *string       `gorm:"column:phone_number" json:"phone_number,omitempty"`
	Status       AccountStatus `gorm:"column:status;default:active" json:"status"`
	LastLoginAt  *time.Time    `gorm:"column:last_login_at" json:"last_login_at,omitempty"`
	CreatedAt    time.Time     `gorm:"column:created_at;autoCreateTime" json:"created_at"`
	UpdatedAt    time.Time     `gorm:"column:updated_at;autoUpdateTime" json:"updated_at"`
}

func (Staff) TableName() string { return "staff" }

type Driver struct {
	StaffID       int          `gorm:"column:staff_id;primaryKey" json:"staff_id"`
	LicenseNumber string       `gorm:"column:license_number;uniqueIndex" json:"license_number"`
	LicenseExpiry time.Time    `gorm:"column:license_expiry;type:date" json:"license_expiry"`
	Status        DriverStatus `gorm:"column:status;default:available" json:"status"`
	RatingAvg     *float64     `gorm:"column:rating_avg" json:"rating_avg,omitempty"`
}

func (Driver) TableName() string { return "driver" }

type PasswordResetToken struct {
	TokenID     int64      `gorm:"column:token_id;primaryKey;autoIncrement" json:"token_id"`
	PassengerID *int       `gorm:"column:passenger_id" json:"passenger_id,omitempty"`
	StaffID     *int       `gorm:"column:staff_id" json:"staff_id,omitempty"`
	TokenHash   string     `gorm:"column:token_hash;uniqueIndex" json:"-"`
	ExpiresAt   time.Time  `gorm:"column:expires_at" json:"expires_at"`
	UsedAt      *time.Time `gorm:"column:used_at" json:"used_at,omitempty"`
	CreatedAt   time.Time  `gorm:"column:created_at;autoCreateTime" json:"created_at"`
}

func (PasswordResetToken) TableName() string { return "password_reset_token" }

type PasswordResetOTP struct {
	ID            string     `gorm:"column:id;primaryKey;type:uuid;default:gen_random_uuid()"`
	PassengerID   *int       `gorm:"column:passenger_id"`
	StaffID       *int       `gorm:"column:staff_id"`
	OTPHash       string     `gorm:"column:otp_hash"`
	ExpiresAt     time.Time  `gorm:"column:expires_at"`
	Attempts      int        `gorm:"column:attempts"`
	VerifiedAt    *time.Time `gorm:"column:verified_at"`
	InvalidatedAt *time.Time `gorm:"column:invalidated_at"`
	CreatedAt     time.Time  `gorm:"column:created_at;autoCreateTime"`
}

func (PasswordResetOTP) TableName() string { return "password_reset_otps" }

type RefreshToken struct {
	TokenID     int64      `gorm:"column:token_id;primaryKey;autoIncrement" json:"token_id"`
	PassengerID *int       `gorm:"column:passenger_id" json:"passenger_id,omitempty"`
	StaffID     *int       `gorm:"column:staff_id" json:"staff_id,omitempty"`
	TokenHash   string     `gorm:"column:token_hash;uniqueIndex" json:"-"`
	ExpiresAt   time.Time  `gorm:"column:expires_at" json:"expires_at"`
	RevokedAt   *time.Time `gorm:"column:revoked_at" json:"revoked_at,omitempty"`
	CreatedAt   time.Time  `gorm:"column:created_at;autoCreateTime" json:"created_at"`
}

func (RefreshToken) TableName() string { return "refresh_token" }

type DeviceToken struct {
	DeviceTokenID int            `gorm:"column:device_token_id;primaryKey;autoIncrement" json:"device_token_id"`
	PassengerID   int            `gorm:"column:passenger_id" json:"passenger_id"`
	Token         string         `gorm:"column:token;uniqueIndex" json:"token"`
	Platform      DevicePlatform `gorm:"column:platform" json:"platform"`
	CreatedAt     time.Time      `gorm:"column:created_at;autoCreateTime" json:"created_at"`
}

func (DeviceToken) TableName() string { return "device_token" }

// ======================= Vehicles =======================

type VehicleType struct {
	VehicleTypeID int     `gorm:"column:vehicle_type_id;primaryKey;autoIncrement" json:"vehicle_type_id"`
	TypeName      string  `gorm:"column:type_name;uniqueIndex" json:"type_name"`
	Description   *string `gorm:"column:description" json:"description,omitempty"`
}

func (VehicleType) TableName() string { return "vehicle_type" }

type Vehicle struct {
	VehicleID     int           `gorm:"column:vehicle_id;primaryKey;autoIncrement" json:"vehicle_id"`
	VehicleTypeID int           `gorm:"column:vehicle_type_id;index" json:"vehicle_type_id"`
	LicensePlate  string        `gorm:"column:license_plate;uniqueIndex" json:"license_plate"`
	VehicleClass  VehicleClass  `gorm:"column:vehicle_class;default:normal" json:"vehicle_class"`
	SeatCapacity  int           `gorm:"column:seat_capacity" json:"seat_capacity"`
	Facilities    JSONB         `gorm:"column:facilities;type:jsonb;default:'[]'" json:"facilities" swaggertype:"array,string"`
	Image         *string       `gorm:"column:image" json:"image,omitempty"`
	Status        VehicleStatus `gorm:"column:status;default:available" json:"status"`
	CreatedAt     time.Time     `gorm:"column:created_at;autoCreateTime" json:"created_at"`
}

func (Vehicle) TableName() string { return "vehicle" }

type Seat struct {
	SeatID     int    `gorm:"column:seat_id;primaryKey;autoIncrement" json:"seat_id"`
	VehicleID  int    `gorm:"column:vehicle_id" json:"vehicle_id"`
	SeatNumber string `gorm:"column:seat_number" json:"seat_number"`
	SeatRow    int    `gorm:"column:seat_row" json:"seat_row"`
	SeatColumn int    `gorm:"column:seat_column" json:"seat_column"`
}

func (Seat) TableName() string { return "seat" }

// ======================= Routes =======================

type Location struct {
	LocationID int      `gorm:"column:location_id;primaryKey;autoIncrement" json:"location_id"`
	Name       string   `gorm:"column:name;uniqueIndex" json:"name"`
	NameKm     *string  `gorm:"column:name_km" json:"name_km,omitempty"`
	Address    *string  `gorm:"column:address" json:"address,omitempty"`
	Latitude   *float64 `gorm:"column:latitude" json:"latitude,omitempty"`
	Longitude  *float64 `gorm:"column:longitude" json:"longitude,omitempty"`
}

func (Location) TableName() string { return "location" }

type Station struct {
	StationID     int      `gorm:"column:station_id;primaryKey;autoIncrement" json:"station_id"`
	LocationID    int      `gorm:"column:location_id;not null;index" json:"location_id"`
	StopName      string   `gorm:"column:stop_name;not null" json:"stop_name"`
	Address       *string  `gorm:"column:address" json:"address,omitempty"`
	Latitude      *float64 `gorm:"column:latitude" json:"latitude,omitempty"`
	Longitude     *float64 `gorm:"column:longitude" json:"longitude,omitempty"`
	GooglePlaceID *string  `gorm:"column:google_place_id" json:"google_place_id,omitempty"`
	RouteID       *int     `gorm:"column:route_id" json:"route_id"`
	StopOrder     *int     `gorm:"column:stop_order" json:"stop_order"`
	ArrivalOffset *string  `gorm:"column:arrival_offset" json:"-"`
}

func (Station) TableName() string { return "station" }

type Route struct {
	RouteID           int         `gorm:"column:route_id;primaryKey;autoIncrement" json:"route_id"`
	OriginID          int         `gorm:"column:origin_id" json:"origin_id"`
	DestinationID     int         `gorm:"column:destination_id" json:"destination_id"`
	DistanceKm        float64     `gorm:"column:distance_km" json:"distance_km"`
	EstimatedDuration string      `gorm:"column:estimated_duration" json:"estimated_duration"` // INTERVAL
	Status            RouteStatus `gorm:"column:status;default:active" json:"status"`
}

func (Route) TableName() string { return "route" }

// ======================= Trips =======================

type Trip struct {
	TripID            int        `gorm:"column:trip_id;primaryKey;autoIncrement" json:"trip_id"`
	RouteID           int        `gorm:"column:route_id" json:"route_id"`
	VehicleID         int        `gorm:"column:vehicle_id" json:"vehicle_id"`
	DriverID          int        `gorm:"column:driver_id" json:"driver_id"`
	DepartureDatetime time.Time  `gorm:"column:departure_datetime" json:"departure_datetime"`
	ArrivalDatetime   time.Time  `gorm:"column:arrival_datetime" json:"arrival_datetime"`
	TicketPrice       float64    `gorm:"column:ticket_price" json:"ticket_price"`
	DiscountPercent   float64    `gorm:"column:discount_percent;default:0" json:"discount_percent"`
	FinalPrice        float64    `gorm:"column:final_price;->" json:"final_price"` // generated column, read-only
	Status            TripStatus `gorm:"column:status;default:scheduled" json:"status"`
	CreatedAt         time.Time  `gorm:"column:created_at;autoCreateTime" json:"created_at"`
}

func (Trip) TableName() string { return "trip" }

type TripSeat struct {
	TripSeatID        int            `gorm:"column:trip_seat_id;primaryKey;autoIncrement" json:"trip_seat_id"`
	TripID            int            `gorm:"column:trip_id" json:"trip_id"`
	SeatID            int            `gorm:"column:seat_id" json:"seat_id"`
	Status            TripSeatStatus `gorm:"column:status;default:available" json:"status"`
	HeldByPassengerID *int           `gorm:"column:held_by_passenger_id" json:"held_by_passenger_id,omitempty"`
	HoldExpiresAt     *time.Time     `gorm:"column:hold_expires_at" json:"hold_expires_at,omitempty"`
}

func (TripSeat) TableName() string { return "trip_seat" }

// ======================= Booking / Payment =======================

type Booking struct {
	BookingID      int           `gorm:"column:booking_id;primaryKey;autoIncrement" json:"booking_id"`
	PassengerID    *int          `gorm:"column:passenger_id;index" json:"passenger_id,omitempty"`
	StaffID        *int          `gorm:"column:staff_id" json:"staff_id,omitempty"`
	TripID         int           `gorm:"column:trip_id;index" json:"trip_id"`
	BoardingStopID *int          `gorm:"column:boarding_stop_id" json:"boarding_stop_id,omitempty"`
	DropoffStopID  *int          `gorm:"column:dropoff_stop_id" json:"dropoff_stop_id,omitempty"`
	PassengerName  *string       `gorm:"column:passenger_name" json:"passenger_name,omitempty"`
	PassengerPhone *string       `gorm:"column:passenger_phone" json:"passenger_phone,omitempty"`
	BookingCode    string        `gorm:"column:booking_code;uniqueIndex" json:"booking_code"`
	QRCode         *string       `gorm:"column:qr_code" json:"qr_code,omitempty"`
	TotalAmount    float64       `gorm:"column:total_amount" json:"total_amount"`
	BookingStatus  BookingStatus `gorm:"column:booking_status;index;default:pending" json:"booking_status"`
	BookingDate    time.Time     `gorm:"column:booking_date;autoCreateTime" json:"booking_date"`
	ExpiresAt      *time.Time    `gorm:"column:expires_at" json:"expires_at,omitempty"`
	CancelledAt    *time.Time    `gorm:"column:cancelled_at" json:"cancelled_at,omitempty"`
	CancelReason   *string       `gorm:"column:cancel_reason" json:"cancel_reason,omitempty"`
}

func (Booking) TableName() string { return "booking" }

type BookingSeat struct {
	BookingSeatID int        `gorm:"column:booking_seat_id;primaryKey;autoIncrement" json:"booking_seat_id"`
	BookingID     int        `gorm:"column:booking_id;index" json:"booking_id"`
	TripSeatID    int        `gorm:"column:trip_seat_id" json:"trip_seat_id"`
	Price         float64    `gorm:"column:price" json:"price"`
	IsActive      bool       `gorm:"column:is_active;default:true" json:"is_active"`
	CheckedInAt   *time.Time `gorm:"column:checked_in_at" json:"checked_in_at,omitempty"`
}

func (BookingSeat) TableName() string { return "booking_seat" }

type PaymentMethod struct {
	PaymentMethodID int    `gorm:"column:payment_method_id;primaryKey;autoIncrement" json:"payment_method_id"`
	Code            string `gorm:"column:code;uniqueIndex" json:"code"`
	Name            string `gorm:"column:name" json:"name"`
	IsActive        bool   `gorm:"column:is_active;default:true" json:"is_active"`
}

func (PaymentMethod) TableName() string { return "payment_method" }

type Payment struct {
	PaymentID       int64           `gorm:"column:payment_id;primaryKey;autoIncrement" json:"payment_id"`
	BookingID       int64           `gorm:"column:booking_id;not null;index" json:"booking_id"`
	PaymentMethodID int64           `gorm:"column:payment_method_id;not null" json:"payment_method_id"`
	Amount          decimal.Decimal `gorm:"column:amount;type:numeric(12,2);not null" json:"amount"`
	Currency        string          `gorm:"column:currency;type:varchar(3);not null;default:USD" json:"currency"`
	PaymentStatus   PaymentStatus   `gorm:"column:payment_status;type:varchar(20);not null;index;default:PENDING" json:"payment_status"`
	TransactionRef  string          `gorm:"column:transaction_ref;type:varchar(100);not null;uniqueIndex" json:"transaction_ref"`
	ABAApprovalCode *string         `gorm:"column:aba_approval_code;type:varchar(100)" json:"aba_approval_code,omitempty"`
	PaidAt          *time.Time      `gorm:"column:paid_at" json:"paid_at,omitempty"`
	RefundAmount    decimal.Decimal `gorm:"column:refund_amount;type:numeric(12,2);not null;default:0" json:"refund_amount"`
	RefundedAt      *time.Time      `gorm:"column:refunded_at" json:"refunded_at,omitempty"`
	CreatedAt       time.Time       `gorm:"column:created_at;autoCreateTime" json:"created_at"`
	UpdatedAt       time.Time       `gorm:"column:updated_at;autoUpdateTime" json:"updated_at"`
	QRString        *string         `gorm:"column:qr_string" json:"-"`
	QRImage         *string         `gorm:"column:qr_image" json:"-"`
	QRDeeplink      *string         `gorm:"column:qr_deeplink" json:"-"`
}

func (Payment) TableName() string { return "payments" }

type Invoice struct {
	InvoiceID     int       `gorm:"column:invoice_id;primaryKey;autoIncrement" json:"invoice_id"`
	PaymentID     int64     `gorm:"column:payment_id;uniqueIndex" json:"payment_id"`
	InvoiceNumber string    `gorm:"column:invoice_number;uniqueIndex" json:"invoice_number"`
	IssuedDate    time.Time `gorm:"column:issued_date;autoCreateTime" json:"issued_date"`
	InvoiceFile   *string   `gorm:"column:invoice_file" json:"invoice_file,omitempty"`
}

func (Invoice) TableName() string { return "invoice" }

// ======================= Notification / Rating / Audit =======================

type NotificationTemplate struct {
	TemplateID      int    `gorm:"column:template_id;primaryKey;autoIncrement" json:"template_id"`
	Name            string `gorm:"column:name" json:"name"`
	Type            string `gorm:"column:type;uniqueIndex" json:"type"`
	ContentTemplate string `gorm:"column:content_template" json:"content_template"`
}

func (NotificationTemplate) TableName() string { return "notification_template" }

type Notification struct {
	NotificationID int       `gorm:"column:notification_id;primaryKey;autoIncrement" json:"notification_id"`
	TemplateID     *int      `gorm:"column:template_id" json:"template_id,omitempty"`
	PassengerID    *int      `gorm:"column:passenger_id" json:"passenger_id,omitempty"`
	StaffID        *int      `gorm:"column:staff_id" json:"staff_id,omitempty"`
	BookingID      *int      `gorm:"column:booking_id" json:"booking_id,omitempty"`
	TripID         *int      `gorm:"column:trip_id" json:"trip_id,omitempty"`
	Title          string    `gorm:"column:title" json:"title"`
	Message        string    `gorm:"column:message" json:"message"`
	IsRead         bool      `gorm:"column:is_read;default:false" json:"is_read"`
	SentAt         time.Time `gorm:"column:sent_at;autoCreateTime" json:"sent_at"`
}

func (Notification) TableName() string { return "notification" }

type Rating struct {
	RatingID      int       `gorm:"column:rating_id;primaryKey;autoIncrement" json:"rating_id"`
	BookingID     int       `gorm:"column:booking_id;uniqueIndex" json:"booking_id"`
	PassengerID   int       `gorm:"column:passenger_id" json:"passenger_id"`
	VehicleRating int16     `gorm:"column:vehicle_rating" json:"vehicle_rating"`
	DriverRating  int16     `gorm:"column:driver_rating" json:"driver_rating"`
	ServiceRating int16     `gorm:"column:service_rating" json:"service_rating"`
	Comment       *string   `gorm:"column:comment" json:"comment,omitempty"`
	CreatedAt     time.Time `gorm:"column:created_at;autoCreateTime" json:"created_at"`
}

func (Rating) TableName() string { return "rating" }

type AuditLog struct {
	AuditID   int64     `gorm:"column:audit_id;primaryKey;autoIncrement" json:"audit_id"`
	StaffID   *int      `gorm:"column:staff_id" json:"staff_id,omitempty"`
	Action    string    `gorm:"column:action" json:"action"`
	Entity    string    `gorm:"column:entity;index:idx_audit_entity" json:"entity"`
	EntityID  *string   `gorm:"column:entity_id;index:idx_audit_entity" json:"entity_id,omitempty"`
	Details   JSONB     `gorm:"column:details;type:jsonb" json:"details,omitempty"`
	CreatedAt time.Time `gorm:"column:created_at;autoCreateTime" json:"created_at"`
}

func (AuditLog) TableName() string { return "audit_log" }

package dto

const (
	ScaleStatusOK          = "ok"
	ScaleStatusMalfunction = "malfunction"
	ScaleStatusOffline     = "offline"

	CameraStatusOK      = "ok"
	CameraStatusOffline = "offline"
)

type PolygonRef struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	FilledDays int    `json:"filledDays,omitempty"`
}

type PolygonItem struct {
	ID                       int64    `json:"id"`
	Name                     string   `json:"name"`
	GpsLat                   *float64 `json:"gps_lat"`
	GpsLng                   *float64 `json:"gps_lng"`
	ContactName              *string  `json:"contact_name"`
	ContactPhone             *string  `json:"contact_phone"`
	IsActive                 bool     `json:"is_active"`
	SortOrder                int      `json:"sort_order"`
	TodayWeighingsCount      int64    `json:"today_weighings_count"`
	TotalWeighingsCount      int64    `json:"total_weighings_count"`
	LastWeighedAt            *string  `json:"last_weighed_at"`
	WeighGateOnline           bool     `json:"weigh_gate_online"`
	WeighGateCameraConnected  bool     `json:"weigh_gate_camera_connected"`
	WeighGateScaleConnected   bool     `json:"weigh_gate_scale_connected"`
	WeighGateScaleMalfunction bool     `json:"weigh_gate_scale_malfunction"`
	WeighGateScaleZeroKg      *int     `json:"weigh_gate_scale_zero_kg"`
	WeighGateLastSeenAt       *string  `json:"weigh_gate_last_seen_at"`
}

type PolygonActivityItem struct {
	ID           int64       `json:"id"`
	Polygon      *PolygonRef `json:"polygon"`
	ScaleStatus  string      `json:"scale_status"`
	CameraStatus string      `json:"camera_status"`
	ScaleZeroKg  *int        `json:"scale_zero_kg"`
	CreatedAt    *string     `json:"created_at"`
}

type PolygonActivityListResponse struct {
	Items      []PolygonActivityItem `json:"items"`
	Pagination Pagination            `json:"pagination"`
}

type PolygonsListResponse struct {
	Items             []PolygonItem `json:"items"`
	WeighGatePassword string        `json:"weigh_gate_password"`
}

type PolygonDetailResponse struct {
	Data PolygonItem `json:"data"`
}

type PolygonReorderEntry struct {
	ID       int64
	Position int
}

type Pagination struct {
	CurrentPage  int   `json:"current_page"`
	TotalPages   int   `json:"total_pages"`
	TotalItems   int64 `json:"total_items"`
	ItemsPerPage int   `json:"items_per_page"`
}

type WeighingVehicleRef struct {
	ID            int64    `json:"id"`
	LicenseNumber string   `json:"license_number"`
	Model         *string  `json:"model"`
	Type          *string  `json:"type"`
	Volume        *float64 `json:"volume"`
	NetWeight     *float64 `json:"net_weight"`
	Status        string   `json:"status"`
}

type WeighingItem struct {
	ID          int64               `json:"id"`
	Polygon     *PolygonRef         `json:"polygon"`
	Vehicle     *WeighingVehicleRef `json:"vehicle"`
	Plate     string              `json:"plate"`
	WeightKg  int                 `json:"weight_kg"`
	HasPhoto  bool                `json:"has_photo"`
	WeighedAt *string             `json:"weighed_at"`
	CreatedAt *string             `json:"created_at"`
}

type WeighingSummary struct {
	TotalCount    int64 `json:"total_count"`
	TotalWeightKg int64 `json:"total_weight_kg"`
}

type WeighingsListResponse struct {
	Items      []WeighingItem  `json:"items"`
	Summary    WeighingSummary `json:"summary"`
	Pagination Pagination      `json:"pagination"`
}

type WeighingDetailResponse struct {
	Data WeighingItem `json:"data"`
}

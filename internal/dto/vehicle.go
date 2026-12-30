package dto

const (
	VehicleStatusActive     = "active"
	VehicleStatusInactive   = "inactive"
	VehicleStatusWrittenOff = "written_off"
)

func IsValidVehicleStatus(status string) bool {
	switch status {
	case VehicleStatusActive, VehicleStatusInactive, VehicleStatusWrittenOff:
		return true
	default:
		return false
	}
}

func VehicleStatusLabel(status string) string {
	switch status {
	case VehicleStatusActive:
		return "В работе"
	case VehicleStatusInactive:
		return "Неактивна"
	case VehicleStatusWrittenOff:
		return "Списана"
	default:
		return status
	}
}

type VehicleOrgRef struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	IsActive bool   `json:"is_active"`
}

type VehicleDriverRef struct {
	ID         int64   `json:"id"`
	Lastname   *string `json:"lastname"`
	Firstname  *string `json:"firstname"`
	Patronymic *string `json:"patronymic"`
}

type VehicleAuthorRef struct {
	ID        int64   `json:"id"`
	Lastname  *string `json:"lastname"`
	Firstname *string `json:"firstname"`
}

type VehicleItem struct {
	ID                  int64             `json:"id"`
	LicenseNumber       string            `json:"license_number"`
	PolygonIDs          []int64           `json:"polygon_ids"`
	Polygons            []PolygonRef      `json:"polygons"`
	Model               *string           `json:"model"`
	Type                *string           `json:"type"`
	Volume              *float64          `json:"volume"`
	NetWeight           *float64          `json:"net_weight"`
	CompactionRatio     *float64          `json:"compaction_ratio"`
	FuelConsumptionNorm *float64          `json:"fuel_consumption_norm"`
	PlannedWriteOff     *string           `json:"planned_write_off"`
	Status              string            `json:"status"`
	StatusLabel         string            `json:"status_label"`
	Organization        *VehicleOrgRef    `json:"organization"`
	Driver              *VehicleDriverRef `json:"driver"`
	CreatedBy           *VehicleAuthorRef `json:"created_by"`
	UpdatedBy           *VehicleAuthorRef `json:"updated_by"`
	CreatedAt           *string           `json:"created_at"`
	UpdatedAt           *string           `json:"updated_at"`
}

type VehiclesListResponse struct {
	Items      []VehicleItem `json:"items"`
	Pagination Pagination    `json:"pagination"`
}

type VehicleDetailResponse struct {
	Data VehicleItem `json:"data"`
}

type VehiclesImportResponse struct {
	Created int `json:"created"`
	Skipped int `json:"skipped"`
	Invalid int `json:"invalid"`
	Total   int `json:"total"`
}

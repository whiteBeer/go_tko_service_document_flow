package dto

import "net/http"

// Коды ошибок SPA API — строго совпадают со словарём spaApiErrorDictionary.ts.
const (
	ErrUnauthorized             = "unauthorized"
	ErrAccessDenied             = "access_denied"
	ErrInvalidJSON              = "invalid_json"
	ErrUpdateFieldsRequired     = "update_fields_required"
	ErrOrganizationNotFound     = "organization_not_found"
	ErrUserNotFound             = "user_not_found"
	ErrDirectoryUnavailable     = "directory_service_unavailable"
	ErrInternal                 = "internal_error"

	ErrPolygonNotFound           = "polygon_not_found"
	ErrPolygonNameRequired       = "polygon_name_required"
	ErrPolygonNameExists         = "polygon_name_exists"
	ErrPolygonInvalidCoordinates = "polygon_invalid_coordinates"
	ErrPolygonReorderInvalid     = "polygon_reorder_invalid"

	ErrTkoOrganizationNameRequired = "tko_organization_name_required"
	ErrTkoOrganizationNameExists   = "tko_organization_name_exists"
	ErrTkoOrganizationInvalidINN   = "tko_organization_invalid_inn"
	ErrTkoOrganizationDskIDExists  = "tko_organization_dsk_id_exists"
	ErrTkoOrganizationDskNotRoot   = "tko_organization_dsk_not_root"
	ErrTkoOrganizationInactive     = "tko_organization_inactive"
	ErrTkoOrganizationHasVehicles  = "tko_organization_has_vehicles"

	ErrVehicleNotFound        = "tko_vehicle_not_found"
	ErrVehicleLicenseRequired = "tko_vehicle_license_required"
	ErrVehicleLicenseExists   = "tko_vehicle_license_exists"
	ErrVehicleInvalidStatus   = "tko_vehicle_invalid_status"
	ErrVehicleInvalidNumber   = "tko_vehicle_invalid_number"
	ErrVehicleInvalidDate     = "tko_vehicle_invalid_date"
	ErrVehicleInvalidPolygons = "tko_vehicle_invalid_polygons"
	ErrVehicleImportInvalid   = "tko_vehicle_import_invalid"

	ErrWeighingNotFound      = "tko_weighing_not_found"
	ErrWeighingPhotoNotFound = "tko_weighing_photo_not_found"
	ErrWeighingInvalidDate   = "tko_weighing_invalid_date"
	ErrWeighingInvalidPlate  = "tko_weighing_invalid_plate"
	ErrWeighingInvalidWeight = "tko_weighing_invalid_weight"
	ErrWeighingDuplicate     = "tko_weighing_duplicate"

	ErrWeighGateUnauthorized    = "weigh_gate_unauthorized"
	ErrWeighGateNotConfigured   = "weigh_gate_not_configured"
	ErrWeighGatePolygonRequired = "weigh_gate_polygon_required"
	ErrWeighGateInvalidPayload  = "weigh_gate_invalid_payload"

	ErrStartAndEndDateRequired = "start_date_and_end_date_required"
	ErrInvalidDateFormat       = "invalid_date_format"
	ErrInvalidDateRange        = "invalid_date_range"
	ErrPeriodTooLong           = "period_too_long"
	ErrTkoExportPeriodTooLong  = "tko_export_period_too_long"
	ErrTkoExportEmpty          = "tko_export_empty"

	ErrTkoInvalidDate             = "tko_invalid_date"
	ErrTkoInvalidNumber           = "tko_invalid_number"
	ErrTkoEmptyPayload            = "tko_empty_payload"
	ErrTkoInvalidMachineryVehicle = "tko_invalid_machinery_vehicle"

	ErrMachineryVehicleNotFound     = "tko_machinery_vehicle_not_found"
	ErrMachineryVehicleNameRequired = "tko_machinery_vehicle_name_required"
	ErrMachineryVehicleNameExists   = "tko_machinery_vehicle_name_exists"
	ErrMachineryVehicleInvalidSort  = "tko_machinery_vehicle_invalid_sort_order"
	ErrMachineryVehicleHasWorks     = "tko_machinery_vehicle_has_works"
)

// APIError — структурированная бизнес-ошибка для единого маппинга в HTTP-статус и JSON-тело.
type APIError struct {
	Status int
	Code   string
	Extra  map[string]any
}

func (e *APIError) Error() string {
	return e.Code
}

func NewAPIError(status int, code string) *APIError {
	return &APIError{Status: status, Code: code}
}

func NewAPIErrorWithExtra(status int, code string, extra map[string]any) *APIError {
	return &APIError{Status: status, Code: code, Extra: extra}
}

func (e *APIError) Body() map[string]any {
	body := map[string]any{"error": e.Code}
	for k, v := range e.Extra {
		body[k] = v
	}
	return body
}

// BadRequest / NotFound / Conflict — короткие конструкторы.
func BadRequest(code string) *APIError       { return NewAPIError(http.StatusBadRequest, code) }
func NotFound(code string) *APIError         { return NewAPIError(http.StatusNotFound, code) }
func Conflict(code string) *APIError         { return NewAPIError(http.StatusConflict, code) }
func Unprocessable(code string) *APIError    { return NewAPIError(http.StatusUnprocessableEntity, code) }
func ServiceUnavailable(code string) *APIError { return NewAPIError(http.StatusServiceUnavailable, code) }

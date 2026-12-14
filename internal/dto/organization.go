package dto

type TkoOrganizationItem struct {
	ID            int64   `json:"id"`
	Name          string  `json:"name"`
	DskOrgID      *int64  `json:"dsk_org_id"`
	INN           *string `json:"inn"`
	Phone         *string `json:"phone"`
	IsActive      bool    `json:"is_active"`
	VehiclesCount int64   `json:"vehicles_count"`
	CreatedAt     *string `json:"created_at"`
	UpdatedAt     *string `json:"updated_at"`
}

type TkoOrganizationsListResponse struct {
	Items []TkoOrganizationItem `json:"items"`
}

type TkoOrganizationDetailResponse struct {
	Data TkoOrganizationItem `json:"data"`
}

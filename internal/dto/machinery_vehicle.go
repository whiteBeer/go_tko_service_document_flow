package dto

type TkoMachineryVehicleItem struct {
	ID                int64   `json:"id"`
	Name              string  `json:"name"`
	IsActive          bool    `json:"is_active"`
	SortOrder         int     `json:"sort_order"`
	DefaultPolygonIDs []int64 `json:"default_polygon_ids"`
	WorksCount        int64   `json:"works_count"`
	CreatedAt         *string `json:"created_at"`
	UpdatedAt         *string `json:"updated_at"`
}

type TkoMachineryVehiclesListResponse struct {
	Items []TkoMachineryVehicleItem `json:"items"`
}

type TkoMachineryVehicleDetailResponse struct {
	Data TkoMachineryVehicleItem `json:"data"`
}

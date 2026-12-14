package dto

type WeighGateWeighingResponse struct {
	OK        bool   `json:"ok"`
	ID        *int64 `json:"id,omitempty"`
	Duplicate bool   `json:"duplicate"`
}

type OkResponse struct {
	OK bool `json:"ok"`
}

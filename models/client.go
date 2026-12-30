package models

import "time"

type Client struct {
	ID             string    `json:"id"`
	AgencyID       string    `json:"agencyId"`
	Name           string    `json:"name"`
	ContactName    string    `json:"contactName"`
	ContactEmail   string    `json:"contactEmail"`
	IncludedRounds int       `json:"includedRounds"`
	CreatedAt      time.Time `json:"createdAt"`
}

type CreateClientRequest struct {
	Name           string `json:"name"`
	ContactName    string `json:"contactName"`
	ContactEmail   string `json:"contactEmail"`
	IncludedRounds int    `json:"includedRounds"`
}

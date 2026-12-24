package uu

import "errors"

var ErrLoginExpired = errors.New("悠悠有品登录状态失效，请重新登录")

type Status struct {
	LoggedIn  bool   `json:"logged_in"`
	Nickname  string `json:"nickname"`
	UserID    string `json:"user_id"`
	LastError string `json:"last_error"`
}

type SMSInitResult struct {
	SessionID    string `json:"session_id"`
	Mode         string `json:"mode"` // "sms_code" or "sms_up"
	Message      string `json:"message"`
	SmsUpContent string `json:"sms_up_content,omitempty"`
	SmsUpNumber  string `json:"sms_up_number,omitempty"`
}

type WaitDeliverItem struct {
	OrderID  string `json:"order_id"`
	OfferID  string `json:"offer_id"`
	ItemName string `json:"item_name"`
}

type LeaseAsset struct {
	AssetID            string
	TemplateID         int64
	ShortName          string
	LeaseDeposit       float64
	LeaseUnitPrice     float64
	LongLeaseUnitPrice float64
	LeaseMaxDays       int
	IsCanSold          bool
	IsCanLease         bool
	OrderNo            int64
	Price              float64
}

type MarketLeaseItem struct {
	LeaseUnitPrice     float64
	LongLeaseUnitPrice float64
	LeaseDeposit       float64
	CommodityName      string
}

type OnLeaseShelfItem struct {
	AssetID            int64    `json:"AssetId"`
	IsCanLease         bool     `json:"IsCanLease"`
	IsCanSold          bool     `json:"IsCanSold"`
	LeaseMaxDays       int      `json:"LeaseMaxDays"`
	LeaseUnitPrice     float64  `json:"LeaseUnitPrice"`
	LongLeaseUnitPrice *float64 `json:"LongLeaseUnitPrice,omitempty"`
	LeaseDeposit       string   `json:"LeaseDeposit"`
	CompensationType   int      `json:"CompensationType"`
}

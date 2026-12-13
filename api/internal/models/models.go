package models

import (
	"time"

	"go.mongodb.org/mongo-driver/bson/primitive"
)

type Address struct {
	Line1     string `bson:"line1,omitempty" json:"line1,omitempty"`
	Line2     string `bson:"line2,omitempty" json:"line2,omitempty"`
	City      string `bson:"city,omitempty" json:"city,omitempty"`
	State     string `bson:"state,omitempty" json:"state,omitempty"`
	Pincode   string `bson:"pincode,omitempty" json:"pincode,omitempty"`
	StateCode string `bson:"state_code,omitempty" json:"state_code,omitempty"`
}

type User struct {
	ID                 primitive.ObjectID  `bson:"_id,omitempty"`
	Email              string              `bson:"email"`
	PasswordHash       string              `bson:"password_hash"`
	Name               string              `bson:"name"`
	Role               string              `bson:"role"`
	BusinessID         *primitive.ObjectID `bson:"business_id,omitempty"`
	DPDPConsentAt      time.Time           `bson:"dpdp_consent_at"`
	DPDPConsentVersion string              `bson:"dpdp_consent_version"`
	CreatedAt          time.Time           `bson:"created_at"`
	LastLoginAt        *time.Time          `bson:"last_login_at,omitempty"`
	// VoiceVerificationEnabled is the per-user voice lock. The voiceprint
	// itself lives only in the speaker-verification service; the API stores
	// just this flag and when it was enrolled.
	VoiceVerificationEnabled bool       `bson:"voice_verification_enabled,omitempty"`
	VoiceEnrolledAt          *time.Time `bson:"voice_enrolled_at,omitempty"`
}

type Business struct {
	ID               primitive.ObjectID  `bson:"_id,omitempty"`
	Name             string              `bson:"name"`
	NameNormalized   string              `bson:"name_normalized"`
	Industry         string              `bson:"industry,omitempty"`
	UILanguage       string              `bson:"ui_language,omitempty"`
	VoiceLanguage    string              `bson:"voice_language,omitempty"`
	TTSProvider      string              `bson:"tts_provider,omitempty"`
	GSTEnabled       bool                `bson:"gst_enabled"`
	GSTInclusive     bool                `bson:"gst_inclusive"`
	GSTIN            string              `bson:"gstin,omitempty"`
	StateCode        string              `bson:"state_code,omitempty"`
	Address          Address             `bson:"address,omitempty"`
	Phone            string              `bson:"phone,omitempty"`
	UPIID            string              `bson:"upi_id,omitempty"`
	UPIDeferred      bool                `bson:"upi_deferred"`
	InvoicePrefix    string              `bson:"invoice_prefix,omitempty"`
	WalkinCustomerID *primitive.ObjectID `bson:"walkin_customer_id,omitempty"`
	DPDPConsentAt    *time.Time          `bson:"dpdp_consent_at,omitempty"`
	CreatedAt        time.Time           `bson:"created_at"`
	UpdatedAt        time.Time           `bson:"updated_at"`
}

type Customer struct {
	ID             primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	BusinessID     primitive.ObjectID `bson:"business_id" json:"business_id"`
	Name           string             `bson:"name" json:"name"`
	NameNormalized string             `bson:"name_normalized" json:"-"`
	Phone          *string            `bson:"phone,omitempty" json:"phone,omitempty"`
	Email          string             `bson:"email,omitempty" json:"email,omitempty"`
	GSTIN          string             `bson:"gstin,omitempty" json:"gstin,omitempty"`
	Address        Address            `bson:"address,omitempty" json:"address"`
	Notes          string             `bson:"notes,omitempty" json:"notes,omitempty"`
	IsWalkin       bool               `bson:"is_walkin" json:"is_walkin"`
	BalancePaise   int64              `bson:"balance_paise" json:"balance_paise"`
	IsDemo         bool               `bson:"is_demo" json:"is_demo"`
	CreatedVia     string             `bson:"created_via" json:"created_via"`
	CreatedBy      primitive.ObjectID `bson:"created_by,omitempty" json:"created_by,omitempty"`
	CreatedAt      time.Time          `bson:"created_at" json:"created_at"`
	UpdatedAt      time.Time          `bson:"updated_at" json:"updated_at"`

	// Derived on the customer list endpoint; never stored.
	LifetimeSalesPaise int64      `bson:"-" json:"lifetime_sales_paise,omitempty"`
	OpenBills          int        `bson:"-" json:"open_bills,omitempty"`
	AverageBillPaise   int64      `bson:"-" json:"average_bill_paise,omitempty"`
	LastPurchaseAt     *time.Time `bson:"-" json:"last_purchase_at,omitempty"`
}

type Item struct {
	ID                primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	BusinessID        primitive.ObjectID `bson:"business_id" json:"business_id"`
	Name              string             `bson:"name" json:"name"`
	NameNormalized    string             `bson:"name_normalized" json:"-"`
	Aliases           []string           `bson:"aliases,omitempty" json:"aliases,omitempty"`
	Unit              string             `bson:"unit" json:"unit"`
	UnitKind          string             `bson:"unit_kind" json:"unit_kind"`
	PackSize          float64            `bson:"pack_size,omitempty" json:"pack_size,omitempty"`
	PackLabel         string             `bson:"pack_label,omitempty" json:"pack_label,omitempty"`
	QtyOnHand         float64            `bson:"qty_on_hand" json:"qty_on_hand"`
	LowStockThreshold float64            `bson:"low_stock_threshold" json:"low_stock_threshold"`
	CostPricePaise    int64              `bson:"cost_price_paise" json:"cost_price_paise"`
	SellPricePaise    int64              `bson:"sell_price_paise" json:"sell_price_paise"`
	GSTRateBP         int                `bson:"gst_rate_bp" json:"gst_rate_bp"`
	IsDemo            bool               `bson:"is_demo" json:"is_demo"`
	CreatedAt         time.Time          `bson:"created_at" json:"created_at"`
	UpdatedAt         time.Time          `bson:"updated_at" json:"updated_at"`
}

type StockMovement struct {
	ID             primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	BusinessID     primitive.ObjectID `bson:"business_id" json:"business_id"`
	ItemID         primitive.ObjectID `bson:"item_id" json:"item_id"`
	Type           string             `bson:"type" json:"type"`
	QtyDelta       float64            `bson:"qty_delta" json:"qty_delta"`
	QtyBefore      float64            `bson:"qty_before" json:"qty_before"`
	QtyAfter       float64            `bson:"qty_after" json:"qty_after"`
	Unit           string             `bson:"unit" json:"unit"`
	SpokenUnit     string             `bson:"spoken_unit,omitempty" json:"spoken_unit,omitempty"`
	UnitPricePaise int64              `bson:"unit_price_paise" json:"unit_price_paise"`
	TotalPaise     int64              `bson:"total_paise" json:"total_paise"`
	Reason         string             `bson:"reason,omitempty" json:"reason,omitempty"`
	CreatedBy      primitive.ObjectID `bson:"created_by" json:"created_by"`
	TurnID         string             `bson:"turn_id,omitempty" json:"turn_id,omitempty"`
	CreatedAt      time.Time          `bson:"created_at" json:"created_at"`
}

type InvoiceLine struct {
	ItemID          primitive.ObjectID `bson:"item_id,omitempty" json:"item_id,omitempty"`
	Name            string             `bson:"name" json:"name"`
	Qty             float64            `bson:"qty" json:"qty"`
	Unit            string             `bson:"unit" json:"unit"`
	AmountMode      string             `bson:"amount_mode" json:"amount_mode"`
	RatePaise       int64              `bson:"rate_paise" json:"rate_paise"`
	LineAmountPaise int64              `bson:"line_amount_paise" json:"line_amount_paise"`
	RateIsDerived   bool               `bson:"rate_is_derived" json:"rate_is_derived"`
	GSTRateBP       int                `bson:"gst_rate_bp" json:"gst_rate_bp"`
	TaxablePaise    int64              `bson:"taxable_paise" json:"taxable_paise"`
	CGSTPaise       int64              `bson:"cgst_paise" json:"cgst_paise"`
	SGSTPaise       int64              `bson:"sgst_paise" json:"sgst_paise"`
	IGSTPaise       int64              `bson:"igst_paise" json:"igst_paise"`
	LineTotalPaise  int64              `bson:"line_total_paise" json:"line_total_paise"`
}

type CustomerSnapshot struct {
	Name      string `bson:"name" json:"name"`
	Phone     string `bson:"phone,omitempty" json:"phone,omitempty"`
	GSTIN     string `bson:"gstin,omitempty" json:"gstin,omitempty"`
	StateCode string `bson:"state_code,omitempty" json:"state_code,omitempty"`
}

type Invoice struct {
	ID                  primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	BusinessID          primitive.ObjectID `bson:"business_id" json:"business_id"`
	Number              string             `bson:"number" json:"number"`
	FY                  string             `bson:"fy" json:"fy"`
	Seq                 int                `bson:"seq" json:"seq"`
	CustomerID          primitive.ObjectID `bson:"customer_id" json:"customer_id"`
	IsWalkin            bool               `bson:"is_walkin" json:"is_walkin"`
	CustomerSnapshot    CustomerSnapshot   `bson:"customer_snapshot" json:"customer_snapshot"`
	Lines               []InvoiceLine      `bson:"lines" json:"lines"`
	GSTEnabled          bool               `bson:"gst_enabled" json:"gst_enabled"`
	GSTInclusive        bool               `bson:"gst_inclusive" json:"gst_inclusive"`
	PlaceOfSupply       string             `bson:"place_of_supply,omitempty" json:"place_of_supply,omitempty"`
	SubtotalPaise       int64              `bson:"subtotal_paise" json:"subtotal_paise"`
	TaxPaise            int64              `bson:"tax_paise" json:"tax_paise"`
	CGSTPaise           int64              `bson:"cgst_paise" json:"cgst_paise"`
	SGSTPaise           int64              `bson:"sgst_paise" json:"sgst_paise"`
	IGSTPaise           int64              `bson:"igst_paise" json:"igst_paise"`
	RoundOffPaise       int64              `bson:"round_off_paise" json:"round_off_paise"`
	TotalPaise          int64              `bson:"total_paise" json:"total_paise"`
	AdvanceAppliedPaise int64              `bson:"advance_applied_paise" json:"advance_applied_paise"`
	ReceivablePaise     int64              `bson:"receivable_paise" json:"receivable_paise"`
	AmountInWords       string             `bson:"amount_in_words" json:"amount_in_words"`
	Status              string             `bson:"status" json:"status"`
	PaidPaise           int64              `bson:"paid_paise" json:"paid_paise"`
	VoidedAt            *time.Time         `bson:"voided_at,omitempty" json:"voided_at,omitempty"`
	VoidReason          string             `bson:"void_reason,omitempty" json:"void_reason,omitempty"`
	IdempotencyKey      string             `bson:"idempotency_key" json:"idempotency_key"`
	CreatedBy           primitive.ObjectID `bson:"created_by" json:"created_by"`
	TurnID              string             `bson:"turn_id,omitempty" json:"turn_id,omitempty"`
	IsDemo              bool               `bson:"is_demo,omitempty" json:"is_demo,omitempty"`
	IssuedAt            time.Time          `bson:"issued_at" json:"issued_at"`
	CreatedAt           time.Time          `bson:"created_at" json:"created_at"`
}

type LedgerEntry struct {
	ID                  primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	BusinessID          primitive.ObjectID `bson:"business_id" json:"business_id"`
	CustomerID          primitive.ObjectID `bson:"customer_id" json:"customer_id"`
	EntryType           string             `bson:"entry_type" json:"entry_type"`
	AmountPaise         int64              `bson:"amount_paise" json:"amount_paise"`
	Reason              string             `bson:"reason" json:"reason"`
	ReferenceKind       string             `bson:"reference_kind,omitempty" json:"reference_kind,omitempty"`
	ReferenceID         primitive.ObjectID `bson:"reference_id,omitempty" json:"reference_id,omitempty"`
	RunningBalancePaise int64              `bson:"running_balance_paise" json:"running_balance_paise"`
	CreatedAt           time.Time          `bson:"created_at" json:"created_at"`
}

type PaymentAllocation struct {
	InvoiceID   primitive.ObjectID `bson:"invoice_id" json:"invoice_id"`
	AmountPaise int64              `bson:"amount_paise" json:"amount_paise"`
}

type Payment struct {
	ID               primitive.ObjectID  `bson:"_id,omitempty" json:"id"`
	BusinessID       primitive.ObjectID  `bson:"business_id" json:"business_id"`
	CustomerID       primitive.ObjectID  `bson:"customer_id" json:"customer_id"`
	AmountPaise      int64               `bson:"amount_paise" json:"amount_paise"`
	Mode             string              `bson:"mode" json:"mode"`
	Reference        string              `bson:"reference,omitempty" json:"reference,omitempty"`
	Allocations      []PaymentAllocation `bson:"allocations" json:"allocations"`
	UnallocatedPaise int64               `bson:"unallocated_paise" json:"unallocated_paise"`
	ReceivedAt       time.Time           `bson:"received_at" json:"received_at"`
	Voided           bool                `bson:"voided,omitempty" json:"voided,omitempty"`
	VoidedAt         time.Time           `bson:"voided_at,omitempty" json:"voided_at,omitempty"`
	IdempotencyKey   string              `bson:"idempotency_key" json:"idempotency_key"`
	CreatedBy        primitive.ObjectID  `bson:"created_by" json:"created_by"`
	TurnID           string              `bson:"turn_id,omitempty" json:"turn_id,omitempty"`
	IsDemo           bool                `bson:"is_demo,omitempty" json:"is_demo,omitempty"`
	CreatedAt        time.Time           `bson:"created_at" json:"created_at"`
}

// AuditEvent records one mutation of business data. It is written in the same
// transaction as the change so a committed write always has an audit row.
type AuditEvent struct {
	ID          primitive.ObjectID `bson:"_id,omitempty"`
	BusinessID  primitive.ObjectID `bson:"business_id"`
	UserID      primitive.ObjectID `bson:"user_id,omitempty"`
	Action      string             `bson:"action"`
	TargetKind  string             `bson:"target_kind,omitempty"`
	TargetID    primitive.ObjectID `bson:"target_id,omitempty"`
	AmountPaise int64              `bson:"amount_paise,omitempty"`
	Summary     string             `bson:"summary,omitempty"`
	TurnID      string             `bson:"turn_id,omitempty"`
	At          time.Time          `bson:"at"`
}

type Note struct {
	ID         primitive.ObjectID `bson:"_id,omitempty" json:"id"`
	BusinessID primitive.ObjectID `bson:"business_id" json:"business_id"`
	CustomerID primitive.ObjectID `bson:"customer_id" json:"customer_id"`
	Body       string             `bson:"body" json:"body"`
	CreatedBy  primitive.ObjectID `bson:"created_by" json:"created_by"`
	CreatedVia string             `bson:"created_via" json:"created_via"`
	IsDemo     bool               `bson:"is_demo,omitempty" json:"is_demo,omitempty"`
	CreatedAt  time.Time          `bson:"created_at" json:"created_at"`
	UpdatedAt  time.Time          `bson:"updated_at" json:"updated_at"`
}

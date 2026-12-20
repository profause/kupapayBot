package mcpserver

type rateInput struct {
	Base  string `json:"base" jsonschema:"base currency code; supported codes are GHS and XOF"`
	Quote string `json:"quote" jsonschema:"quote currency code; supported codes are GHS and XOF"`
}

type rateOutput struct {
	Base      string `json:"base"`
	Quote     string `json:"quote"`
	Direction string `json:"direction"`
	BuyRate   string `json:"buy_rate" jsonschema:"exact decimal buy rate as returned by KupaPay"`
	MidRate   string `json:"mid_rate" jsonschema:"exact decimal mid rate as returned by KupaPay"`
	SellRate  string `json:"sell_rate" jsonschema:"exact decimal sell rate as returned by KupaPay"`
	CrossRate string `json:"cross_rate" jsonschema:"exact decimal cross rate as returned by KupaPay"`
	CreatedAt string `json:"created_at,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

type quoteInput struct {
	Amount              string `json:"amount" jsonschema:"positive decimal amount in the source currency"`
	SourceCurrency      string `json:"source_currency" jsonschema:"source currency code; supported codes are GHS and XOF"`
	DestinationCurrency string `json:"destination_currency" jsonschema:"destination currency code; supported codes are GHS and XOF"`
	Identifier          string `json:"identifier" jsonschema:"WhatsApp sender ID from trusted conversation metadata"`
}

type paymentMethodsFilterInput struct {
	Currency  string `json:"currency,omitempty" jsonschema:"optional currency code to filter payment methods; supported codes are GHS and XOF"`
	Direction string `json:"direction,omitempty" jsonschema:"optional transfer direction to filter payment methods; supported values are GHS_XOF and XOF_GHS"`
}

type quoteOutput struct {
	ID                  string  `json:"id,omitempty"`
	Amount              string  `json:"amount"`
	SourceCurrency      string  `json:"source_currency"`
	DestinationCurrency string  `json:"destination_currency"`
	Direction           string  `json:"direction,omitempty"`
	ExchangeRate        *string `json:"exchange_rate,omitempty"`
	Fee                 *string `json:"fee,omitempty"`
	ExpiresAt           string  `json:"expires_at,omitempty"`
	TotalAmount         *string `json:"total_amount,omitempty"`
	ReceiveAmount       *string `json:"receive_amount,omitempty"`
	SendCurrency        string  `json:"send_currency,omitempty"`
	ReceiveCurrency     string  `json:"receive_currency,omitempty"`
}

type transferPartyInput struct {
	Address      string `json:"address"`
	MobileNumber string `json:"mobileNumber"`
	Name         string `json:"name"`
}

type transferBeneficiaryInput struct {
	AccountNumber string         `json:"accountNumber"`
	Address       string         `json:"address"`
	Metadata      map[string]any `json:"metadata,omitempty"`
	Name          string         `json:"name"`
	PaymentMethod string         `json:"paymentMethod"`
}

type createTransferInput struct {
	Amount      string                   `json:"amount"`
	Beneficiary transferBeneficiaryInput `json:"beneficiary"`
	Confirmed   bool                     `json:"confirmed"`
	Direction   string                   `json:"direction"`
	Identifier  string                   `json:"identifier"`
	Sender      transferPartyInput       `json:"sender"`
}

type createTransferOutput struct {
	ID        string `json:"id,omitempty"`
	Reference string `json:"reference"`
	Amount    string `json:"amount"`
	Direction string `json:"direction"`
	Status    string `json:"status,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

type paymentInstructionsInput struct {
	Direction         string `json:"direction"`
	Method            string `json:"method"`
	Identifier        string `json:"identifier"`
	TransferReference string `json:"transfer_reference"`
}

type paymentInstructionsOutput struct {
	Account         string `json:"account"`
	Alias           string `json:"alias,omitempty"`
	Currency        string `json:"currency,omitempty"`
	Direction       string `json:"direction"`
	Method          string `json:"method"`
	ProviderName    string `json:"provider_name,omitempty"`
	ReferenceFormat string `json:"reference_format,omitempty"`
	Type            string `json:"type,omitempty"`
}

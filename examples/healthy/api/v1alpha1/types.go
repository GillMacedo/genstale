package v1alpha1

// OrderSpec is what a customer asked for.
type OrderSpec struct {
	CustomerID string     `json:"customerID"`
	Items      []LineItem `json:"items,omitempty"`
	Notes      string     `json:"notes,omitempty"`
	// Labels are copied onto the shipment.
	Labels map[string]string `json:"labels,omitempty"`
	// GiftWrap is set when the customer asked for it.
	GiftWrap *GiftWrap `json:"giftWrap,omitempty"`
}

// LineItem is one product in an order.
type LineItem struct {
	SKU      string `json:"sku"`
	Quantity int32  `json:"quantity"`
}

// GiftWrap is how a gift is wrapped.
type GiftWrap struct {
	Paper   string `json:"paper"`
	Message string `json:"message,omitempty"`
}

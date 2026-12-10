// Package order holds the order state machine.
package order

//go:generate stringer -type=Status -trimprefix=Status

// Status is where an order is in its life.
type Status int

const (
	StatusPending Status = iota
	StatusPaid
	StatusShipped
	StatusRefunded
)

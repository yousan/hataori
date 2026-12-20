package control

import (
	"context"
	"errors"
)

// TrustWithdrawals is an optional in-process owner dashboard capability.
// The socket API and its Trusts/Untrust messages remain unchanged.
type TrustWithdrawals interface {
	TrustWithdrawal(context.Context, string, int64) (TrustWithdrawal, error)
	WithdrawTrust(context.Context, string, int64, string, int64) (TrustWithdrawalReceipt, error)
}

var ErrTrustConflict = errors.New("trust record changed")
var ErrTrustInvalid = errors.New("invalid trust withdrawal")

type TrustWithdrawal struct {
	Record  TrustedFile `json:"record"`
	Version string      `json:"version"`
}
type TrustWithdrawalReceipt struct {
	Scope   string `json:"scope"`
	ID      int64  `json:"id"`
	Removed bool   `json:"removed"`
}

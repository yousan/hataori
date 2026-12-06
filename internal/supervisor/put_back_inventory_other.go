//go:build !linux

package supervisor

func (*putBackInventory) scan(string, putBackInventoryLimits) putBackInventoryResult {
	return putBackInventoryResult{Status: putBackInventoryRefused}
}

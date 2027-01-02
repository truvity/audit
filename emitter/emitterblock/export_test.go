package emitterblock

import "connectrpc.com/connect"

// RefuseUnknown is the check of the decoded request, for a test that builds a service with that check alone.
func RefuseUnknown() []connect.Interceptor {
	return []connect.Interceptor{setAsideUnknown(), refuseUnknown()}
}

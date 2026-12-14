package view

import (
	"testing"

	"github.com/jumpsre/ainm/apps/desktop/port"
)

// knownConsts lists the port constants the tests walk, written out so
// that the tests need no source files. TestCodesCovered (sources_test.go,
// development machine and CI) checks against the port sources that the
// lists are complete.
var knownConsts = func() map[string][]string {
	m := map[string][]string{}
	add := func(typ string, vals ...string) { m[typ] = append(m[typ], vals...) }
	for _, v := range []port.ErrorCode{
		port.ErrValidationFailed, port.ErrUnauthenticated, port.ErrInvalidCredentials, port.ErrSessionRevoked,
		port.ErrAccountDisabled, port.ErrServiceExpired, port.ErrDeviceLimitReached, port.ErrDeviceDisabled,
		port.ErrPasswordChangeRequired, port.ErrRateLimited, port.ErrServiceUnavailable, port.ErrInternal,
		port.ErrServerUnreachable, port.ErrServerUntrusted, port.ErrServerKeyChanged, port.ErrInvalidURL,
		port.ErrRememberUnavailable, port.ErrNotSignedIn, port.ErrInvalidState, port.ErrConfigUnavailable,
		port.ErrConfigRejected, port.ErrAllocationNotFound, port.ErrNotConnected, port.ErrConnectFailed, port.ErrClosed,
		port.ErrHelperCancelled, port.ErrHelperFailed,
	} {
		add("ErrorCode", string(v))
	}
	for _, v := range []port.ProblemCode{
		port.ProblemConfigSignature, port.ProblemConfigUnknownKey, port.ProblemConfigWrongOwner, port.ProblemConfigRollback,
		port.ProblemConfigSchema, port.ProblemConfigGenerate, port.ProblemConfigKernelReject, port.ProblemLeaseExpired,
		port.ProblemAllocationRevoked, port.ProblemNoAllocations, port.ProblemKernelIntegrity, port.ProblemKernelStart,
		port.ProblemKernelExited, port.ProblemNodeUnreachable, port.ProblemEgressUnknown, port.ProblemEgressMismatch,
		port.ProblemServerUnreachable, port.ProblemServerError, port.ProblemDNSNotProxied, port.ProblemIPv6Exposed,
		port.ProblemUnexpectedDirect, port.ProblemDiagUnavailable, port.ProblemSystemProxyUnsupported,
		port.ProblemSystemProxySet, port.ProblemSystemProxyRestore, port.ProblemSystemProxyChanged,
		port.ProblemHelperUnavailable, port.ProblemHelperInstall, port.ProblemHelperUninstall, port.ProblemTUNFailed,
	} {
		add("ProblemCode", string(v))
	}
	for _, v := range []port.EndReason{
		port.ReasonLogout, port.ReasonPasswordChanged, port.ReasonAdmin, port.ReasonDeviceRebound, port.ReasonDeviceDisabled,
		port.ReasonDeviceUnbound, port.ReasonReuseDetected, port.ReasonRevoked, port.ReasonExpired,
	} {
		add("EndReason", string(v))
	}
	for _, v := range []port.ConnectStep{port.StepValidateConfig, port.StepStartKernel, port.StepEstablish, port.StepVerifyEgress} {
		add("ConnectStep", string(v))
	}
	for _, v := range []port.ConnectionState{
		port.StateDisconnected, port.StateConnecting, port.StateConnected, port.StateDisconnecting,
		port.StateReconnecting, port.StateFailed, port.StateBlocked, port.StateConfigInvalid,
	} {
		add("ConnectionState", string(v))
	}
	for _, v := range diagKinds {
		add("DiagKind", string(v))
	}
	for _, v := range []port.ConnectionMode{port.ModeSystemProxy, port.ModeTUN} {
		add("ConnectionMode", string(v))
	}
	for _, v := range []port.HelperStatus{port.HelperUnsupported, port.HelperNotInstalled, port.HelperOutdated, port.HelperReady, port.HelperUnavailable} {
		add("HelperStatus", string(v))
	}
	return m
}()

// The tables translate every listed constant (the same check as
// TestCodesCovered, without the sources, so it also runs on the test
// machine).
func TestTablesCoverKnownConsts(t *testing.T) {
	for typ, table := range map[string]map[string]string{
		"ErrorCode": errorKeys, "ProblemCode": problemTitleKeys, "EndReason": endReasonKeys, "ConnectStep": stepKeys, "DiagKind": diagNameKeys,
		"ConnectionMode": methodKeys, "HelperStatus": helperKeys,
	} {
		for _, v := range knownConsts[typ] {
			if _, ok := table[v]; !ok {
				t.Errorf("%s %q has no text", typ, v)
			}
		}
	}
	for _, v := range knownConsts["ProblemCode"] {
		if _, ok := problemBodyKeys[v]; !ok {
			t.Errorf("ProblemCode %q has no body", v)
		}
	}
}

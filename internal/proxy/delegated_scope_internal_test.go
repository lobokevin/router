package proxy

import (
	"context"
	"testing"

	"weave-os/router/internal/auth"
	"weave-os/router/internal/requestcontext"
	"weave-os/router/internal/subscriptions/entitlement"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseScopedAllowedModelsHeader_TokenIntersectsInstallation(t *testing.T) {
	got, err := ParseScopedAllowedModelsHeader(testSol+","+testTerra+","+testOpus, []string{testSol, testOpus}, []string{testSol, testTerra}, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{testSol}, got.Effective)
	assert.Equal(t, []string{testSol, testTerra}, got.Caller)
}

func TestParseScopedAllowedModelsHeader_HeaderIntersectsToken(t *testing.T) {
	got, err := ParseScopedAllowedModelsHeader(testSol+","+testOpus, nil, []string{testSol, testTerra}, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{testSol}, got.Effective)
	assert.Equal(t, []string{testSol}, got.Caller)
	assert.Equal(t, []string{testSol, testOpus}, got.Requested)
}

func TestParseScopedAllowedModelsHeader_EmptyTokenIntersectionFailsClosed(t *testing.T) {
	_, err := ParseScopedAllowedModelsHeader(testOpus, nil, []string{testSol, testTerra}, nil, nil)
	var scopedErr *DelegatedAllowedModelsError
	require.ErrorAs(t, err, &scopedErr)
	assert.Contains(t, scopedErr.Reason, "delegated session")
}

func TestParseScopedAllowedModelsHeader_UnknownTokenModelFailsClosed(t *testing.T) {
	_, err := ParseScopedAllowedModelsHeader(testSol, nil, []string{"not-a-model"}, nil, nil)
	var scopedErr *DelegatedAllowedModelsError
	require.ErrorAs(t, err, &scopedErr)
	assert.Contains(t, scopedErr.Reason, "not-a-model")
}

func TestParseScopedAllowedModelsHeader_EmptyRestrictKeepsHeaderBehavior(t *testing.T) {
	got, err := ParseScopedAllowedModelsHeader(testSol+","+testOpus, []string{testSol}, nil, nil, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{testSol}, got.Effective)
	assert.Equal(t, []string{testSol, testOpus}, got.Caller)
}

func TestServerSideFallbackEnabled_SuppressedForScopedDelegatedSession(t *testing.T) {
	scoped := auth.WithDelegatedSession(context.Background(), &auth.DelegatedSession{
		IssuerKeyID: "issuer-1", SessionID: "session-1", AllowedModels: []string{testSol},
	})
	assert.False(t, serverSideFallbackEnabled(scoped, true))
	assert.True(t, delegatedSessionModelScoped(scoped))

	unscoped := auth.WithDelegatedSession(context.Background(), &auth.DelegatedSession{
		IssuerKeyID: "issuer-1", SessionID: "session-1",
	})
	assert.True(t, serverSideFallbackEnabled(unscoped, true))
	assert.False(t, delegatedSessionModelScoped(unscoped))

	assert.True(t, serverSideFallbackEnabled(context.Background(), true))
	assert.False(t, serverSideFallbackEnabled(context.Background(), false))
	assert.False(t, delegatedSessionModelScoped(context.Background()))
}

func TestAllowedModelsForRequest_ScopedDelegatedSessionOnDedicatedServingPolicy(t *testing.T) {
	maxCtx := requestcontext.WithServingIdentity(context.Background(), requestcontext.ServingIdentity{Plan: string(entitlement.PlanMax)})
	scoped := auth.WithDelegatedSession(maxCtx, &auth.DelegatedSession{
		IssuerKeyID: "issuer-1", SessionID: "session-1", AllowedModels: []string{testSol, testTerra},
	})

	// The subset injected by middleware is honored even though the Max
	// serving profile otherwise ignores request subsets.
	assert.Equal(t, map[string]struct{}{testSol: {}},
		allowedModelsForRequest(ctxWithRequestSubset(scoped, testSol)))

	// Without an injected subset the restriction still applies: the token's
	// signed list, never an unrestricted nil.
	assert.Equal(t, map[string]struct{}{testSol: {}, testTerra: {}},
		allowedModelsForRequest(scoped))

	// An unscoped session on the same Max identity keeps the dedicated
	// serving policy behavior: subsets stay ignored.
	unscoped := auth.WithDelegatedSession(maxCtx, &auth.DelegatedSession{
		IssuerKeyID: "issuer-1", SessionID: "session-1",
	})
	assert.Nil(t, allowedModelsForRequest(ctxWithRequestSubset(unscoped, testSol)))
}

//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIRecordUsageVIPStacksOnEffectiveRate(t *testing.T) {
	for _, tc := range []struct {
		name     string
		vip      bool
		factor   float64
		override *float64
		want     float64
	}{
		{"group rate", true, 0.8, nil, 0.16},
		{"user rate", true, 0.8, f64p(0.15), 0.12},
		{"non VIP", false, 0.8, nil, 0.2},
		{"unset", true, 0, nil, 0.2},
		{"no markup", true, 1.5, nil, 0.2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := &openAIRecordUsageLogRepoStub{inserted: true}
			users := &openAIRecordUsageUserRepoStub{}
			svc := newOpenAIRecordUsageServiceForTest(logs, users, nil, &openAIUserGroupRateRepoStub{rate: tc.override})
			group := &Group{ID: 42, RateMultiplier: 0.2, VIPRateMultiplier: tc.factor, SearchPricePer1k: f64p(10)}
			user := &User{ID: 7, VIPEnabled: tc.vip}
			usage := OpenAIUsage{InputTokens: 1000, OutputTokens: 500}
			err := svc.RecordUsage(context.Background(), &OpenAIRecordUsageInput{
				Result: &OpenAIForwardResult{Model: "gpt-5.1", RequestID: "vip", Usage: usage, SearchCount: 100},
				APIKey: &APIKey{ID: 1, GroupID: &group.ID, Group: group, User: user},
				User:   user, Account: &Account{ID: 2},
			})
			require.NoError(t, err)
			require.NotNil(t, logs.lastLog)
			base := group.RateMultiplier
			if tc.override != nil {
				base = *tc.override
			}
			// 100 searches cost $1 before the regular rate. Only chat tokens get the VIP discount.
			tokens := expectedOpenAICost(t, svc, "gpt-5.1", usage, 1).TotalCost
			require.Positive(t, tokens)
			require.InDelta(t, tc.want, logs.lastLog.RateMultiplier, 1e-12)
			require.InDelta(t, tokens+1, logs.lastLog.TotalCost, 1e-12)
			require.InDelta(t, tokens*tc.want+base, logs.lastLog.ActualCost, 1e-12)
			require.InDelta(t, logs.lastLog.ActualCost, users.lastAmount, 1e-12)
		})
	}
}

func TestGatewayVIPQuoteAndChargeExcludeStorage(t *testing.T) {
	svc, logs := newGeminiCacheBillingGatewayForTest(t)
	group := &Group{ID: 43, Platform: PlatformGemini, RateMultiplier: 2, VIPRateMultiplier: 0.8}
	user := &User{ID: 7, VIPEnabled: true}
	input := &RecordUsageInput{
		Result: &ForwardResult{Model: "gemini-2.5-pro", RequestID: "vip-cache", Usage: ClaudeUsage{InputTokens: 1000}, CacheStorageTokenHours: 1000},
		APIKey: &APIKey{ID: 1, GroupID: &group.ID, Group: group, User: user},
		User:   user, Account: &Account{ID: 2, Platform: PlatformGemini},
	}
	want := 1000*0.00000125*1.6 + 1000*0.0000045*2
	ctx := context.Background()
	require.InDelta(t, want, svc.QuoteUsageCost(ctx, input), 1e-12)
	require.NoError(t, svc.RecordUsage(ctx, input))
	require.InDelta(t, 1.6, logs.lastLog.RateMultiplier, 1e-12)
	require.InDelta(t, want, logs.lastLog.ActualCost, 1e-12)

	group.SubscriptionType = SubscriptionTypeSubscription
	input.Subscription = &UserSubscription{ID: 42}
	input.Result.RequestID = "vip-subscription"
	want = (1000*0.00000125 + 1000*0.0000045) * 2
	require.InDelta(t, want, svc.QuoteUsageCost(ctx, input), 1e-12)
	require.NoError(t, svc.RecordUsage(ctx, input))
	require.Equal(t, BillingTypeSubscription, logs.lastLog.BillingType)
	require.InDelta(t, 2, logs.lastLog.RateMultiplier, 1e-12)
	require.InDelta(t, want, logs.lastLog.ActualCost, 1e-12)
}

func TestInflightEstimate_VIPDiscountOnlyAppliesToTokens(t *testing.T) {
	svc := newInflightEstimateGateway(t, nil)
	group := &Group{ID: 42, RateMultiplier: 0.2, VIPRateMultiplier: 0.8, SearchPricePer1k: f64p(10),
		ModelPricing: []ChannelModelPricing{{Models: []string{"vip-chat"}, BillingMode: BillingModeToken, InputPrice: f64p(1e-6), OutputPrice: f64p(2e-6)}}}
	key := &APIKey{User: &User{ID: 7, VIPEnabled: true}, GroupID: &group.ID, Group: group}
	req := InflightEstimateRequest{Model: "vip-chat", BodyBytes: 4000, MaxTokens: 500, SearchCalls: 100}
	estimate, priced := svc.EstimateInflightReservation(context.Background(), key, req)
	require.True(t, priced)
	require.InDelta(t, (1000*1e-6+500*2e-6)*0.16+0.2, estimate, 1e-12)
}

func TestVIPPerRequestKeepsRegularRate(t *testing.T) {
	cost := &CostBreakdown{BillingMode: string(BillingModePerRequest), TotalCost: 1, ActualCost: 0.2}
	rate := cost.applyVIPTokenDiscount(&Group{VIPRateMultiplier: 0.8}, &User{VIPEnabled: true}, 0.2)
	require.Equal(t, 0.2, rate)
	require.Equal(t, 0.2, cost.ActualCost)
}

func TestVIPSearchOnlyKeepsRegularRate(t *testing.T) {
	cost := &CostBreakdown{BillingMode: string(BillingModeToken)}
	cost.addSurcharge(1, 0.2)
	rate := cost.applyVIPTokenDiscount(&Group{VIPRateMultiplier: 0.8}, &User{VIPEnabled: true}, 0.2)
	require.Equal(t, 0.2, rate)
	require.Equal(t, 0.2, cost.ActualCost)
}

func TestOpenAIImageTokenPricingDoesNotUseVIPMultiplier(t *testing.T) {
	groupID := int64(44)
	model := "gpt-image-2"
	resolver := newOpenAITokenImageChannelPricingResolverForTest(t, groupID, model)
	group := &Group{ID: groupID, Platform: PlatformOpenAI, RateMultiplier: 2, VIPRateMultiplier: 0.5}
	user := &User{ID: 7, VIPEnabled: true}
	logs := &openAIRecordUsageLogRepoStub{inserted: true}
	svc := newOpenAIRecordUsageServiceForTest(logs, &openAIRecordUsageUserRepoStub{}, nil, nil)
	svc.billingService, svc.resolver = resolver.billingService, resolver
	err := svc.RecordUsage(context.Background(), &OpenAIRecordUsageInput{
		Result: &OpenAIForwardResult{RequestID: "vip-image", Model: model, ImageCount: 1,
			Usage: OpenAIUsage{InputTokens: 100, OutputTokens: 100, ImageOutputTokens: 100}},
		APIKey: &APIKey{ID: 1, GroupID: &groupID, Group: group, User: user},
		User:   user, Account: &Account{ID: 2},
	})
	require.NoError(t, err)
	require.NotNil(t, logs.lastLog)
	require.InDelta(t, 2, logs.lastLog.RateMultiplier, 1e-12)
	require.InDelta(t, 0.0018, logs.lastLog.TotalCost, 1e-12)
	require.InDelta(t, 0.0036, logs.lastLog.ActualCost, 1e-12)
}

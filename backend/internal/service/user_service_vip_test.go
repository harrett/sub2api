package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type vipRequestRepo struct {
	UserRepository
	user        *User
	eligibility *VIPEligibility
	updated     *User
}

func (r *vipRequestRepo) GetByID(context.Context, int64) (*User, error) { return r.user, nil }
func (r *vipRequestRepo) GetVIPEligibility(context.Context, int64) (*VIPEligibility, error) {
	return r.eligibility, nil
}
func (r *vipRequestRepo) Update(_ context.Context, user *User, _ UserUpdateFields) error {
	r.updated = user
	return nil
}

func TestUserServiceRequestVIPRequiresEligibility(t *testing.T) {
	repo := &vipRequestRepo{
		user:        &User{ID: 1},
		eligibility: &VIPEligibility{TotalRedeemedBalance: 499.99},
	}
	_, err := NewUserService(repo, nil, nil, nil).RequestVIP(context.Background(), 1)
	require.ErrorIs(t, err, ErrVIPNotEligible)
	require.Nil(t, repo.updated)
}

func TestUserServiceRequestVIPAcceptsEitherThreshold(t *testing.T) {
	repo := &vipRequestRepo{
		user:        &User{ID: 1},
		eligibility: &VIPEligibility{TotalRedeemedBalance: 500, Eligible: true},
	}
	got, err := NewUserService(repo, nil, nil, nil).RequestVIP(context.Background(), 1)
	require.NoError(t, err)
	require.NotNil(t, got.VIPRequestedAt)
	require.NotNil(t, repo.updated)
}

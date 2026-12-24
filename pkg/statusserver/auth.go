/*
Copyright 2026 The Kubeflow Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package statusserver

import (
	"context"
	"fmt"
	"strings"
	"time"

	authenticationv1 "k8s.io/api/authentication/v1"
	"k8s.io/apiserver/pkg/authentication/authenticator"
	"k8s.io/apiserver/pkg/authentication/serviceaccount"
	"k8s.io/apiserver/pkg/authentication/token/cache"
	"k8s.io/apiserver/pkg/authentication/user"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// tokenReviewCacheTTL is how long a successful token review is reused. It matches the default
// of the Kubernetes components which delegate authentication to the API server. A token can still
// be accepted for this long after it is revoked, e.g. because its pod is deleted.
const tokenReviewCacheTTL = 10 * time.Second

type TokenAuthorizer interface {
	Init(ctx context.Context) error
	Authorize(ctx context.Context, rawIDToken, namespace, trainJobName string) (bool, error)
}

// +kubebuilder:rbac:groups=authentication.k8s.io,resources=tokenreviews,verbs=create

type tokenReviewAuthorizer struct {
	tokens authenticator.Token
}

var _ TokenAuthorizer = &tokenReviewAuthorizer{}

// NewTokenReviewAuthorizer creates a validator for checking a bearer token has permission to
// update the requested train job. Tokens are validated by the Kubernetes API server using the
// TokenReview API, so it works with any service account token issuer configured in the cluster.
// Successful reviews are cached for a short time, so that a node which reports often does not cause an API
// request each time.
func NewTokenReviewAuthorizer(c client.Client) TokenAuthorizer {
	return &tokenReviewAuthorizer{
		// Rejected tokens are not cached, because the API server reports its own transient
		// failures the same way as invalid tokens: unauthenticated, with an error message.
		tokens: cache.New(&tokenReviewer{client: c}, false, tokenReviewCacheTTL, 0),
	}
}

// Init is a no-op: tokens are only reviewed when status updates are received, so the authorizer
// does not depend on any external endpoint at startup.
func (t *tokenReviewAuthorizer) Init(_ context.Context) error {
	return nil
}

func (t *tokenReviewAuthorizer) Authorize(ctx context.Context, authHeader, namespace, trainJobName string) (bool, error) {
	log := ctrl.LoggerFrom(ctx).WithValues("namespace", namespace, "trainJobName", trainJobName)

	rawToken := extractRawToken(authHeader)
	if rawToken == "" {
		log.V(5).Info("Missing or malformed bearer token")
		return false, nil
	}

	// The audience is part of the cache key, so a review is only reused for the same TrainJob.
	audienceCtx := authenticator.WithAudiences(ctx, authenticator.Audiences{TokenAudience(namespace, trainJobName)})
	resp, authenticated, err := t.tokens.AuthenticateToken(audienceCtx, rawToken)
	if err != nil {
		return false, err
	}
	if !authenticated {
		log.V(5).Info("Token is not authenticated for the train job")
		return false, nil
	}

	// Check token is issued to a service account in the same namespace as the train job
	tokenNamespace, _, err := serviceaccount.SplitUsername(resp.User.GetName())
	if err != nil || tokenNamespace != namespace {
		log.V(5).Info("Token is not issued to a service account in the train job namespace",
			"username", resp.User.GetName())
		return false, nil
	}

	return true, nil
}

// tokenReviewer authenticates tokens for the audiences in the context with the TokenReview API.
type tokenReviewer struct {
	client client.Client
}

var _ authenticator.Token = &tokenReviewer{}

// AuthenticateToken asks the API server to check the token signature, expiry, bound pod and audiences.
func (t *tokenReviewer) AuthenticateToken(ctx context.Context, token string) (*authenticator.Response, bool, error) {
	expectedAudiences, _ := authenticator.AudiencesFrom(ctx)
	review := &authenticationv1.TokenReview{
		Spec: authenticationv1.TokenReviewSpec{
			Token:     token,
			Audiences: expectedAudiences,
		},
	}
	if err := t.client.Create(ctx, review); err != nil {
		return nil, false, fmt.Errorf("failed to review token: %w", err)
	}
	audiences := expectedAudiences.Intersect(review.Status.Audiences)
	if !review.Status.Authenticated || len(audiences) == 0 {
		ctrl.LoggerFrom(ctx).V(5).Info("Token review rejected", "expectedAudiences", expectedAudiences,
			"authenticated", review.Status.Authenticated, "audiences", review.Status.Audiences, "error", review.Status.Error)
		return nil, false, nil
	}
	return &authenticator.Response{
		Audiences: audiences,
		User:      &user.DefaultInfo{Name: review.Status.User.Username},
	}, true, nil
}

// extractRawToken returns the credentials of an RFC 7235 "Bearer" Authorization header.
// The scheme is matched case-insensitively, and any amount of surrounding or separating
// whitespace is tolerated. An empty string is returned when the header does not carry
// exactly one bearer credential.
func extractRawToken(authHeader string) string {
	parts := strings.Fields(authHeader)

	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}

	return parts[1]
}

// Copyright (c) 2026, WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

// Package idpapp LISTs aep.wso2.com/v1alpha1 IDPApplication CRs from
// the Kubernetes API. Plain net/http — no controller-runtime, no
// internal/clients/k8s. Not imported by delivery/validation (validation never
// mints from IDPApplication CR status; deploy-wait alone reads this CR).
//
// Lookup is cluster-wide by OpenChoreo labels, not namespaced GET. The
// rendered object lives in the dataplane namespace as
// r-<resourceName>-<environment>-<hash8>; the OC Resource name is on
// openchoreo.dev/resource. LIVE-VERIFIED on expense-secjson: those two
// labels uniquely identify the CR.
package idpapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/wso2/aep/aep-api/internal/clients/httpx"
	"github.com/wso2/aep/aep-api/internal/clients/kubeauth"
	"github.com/wso2/aep/aep-api/internal/clients/requests"
)

const (
	listPath = "/apis/aep.wso2.com/v1alpha1/idpapplications"
	// Labels OpenChoreo stamps on every rendered IDPApplication. The
	// idp-app operator reads openchoreo.dev/resource; environment is
	// stamped by the renderedrelease-controller.
	labelResource    = "openchoreo.dev/resource"
	labelEnvironment = "openchoreo.dev/environment"
)

// Application is the deploy-wait projection of one IDPApplication CR.
// Kept in this package so clients do not import projects (arch: clients ⊥ domains).
type Application struct {
	RedirectURIs       string
	Ready              bool
	Generation         int64
	ObservedGeneration int64
}

// Config wires the Kubernetes API endpoint the client LISTs against.
type Config struct {
	BaseURL     string
	BearerToken string
	// TokenFile is the in-cluster service-account token path. Read on each
	// request so a projected rotation is picked up. Empty when BearerToken
	// is the static KUBE_API_BEARER override.
	TokenFile string
	// CAFile is the in-cluster service-account CA (optional). Empty leaves
	// system roots; tests inject HTTPClient with the httptest cert pool.
	// When set, New fails if the file is unreadable or not PEM.
	CAFile string
	// HTTPClient overrides the default transport (tests). When nil, New
	// builds one from CAFile + httpx correlation wrap + retry.
	HTTPClient *http.Client
}

// Client LISTs IDPApplications by OpenChoreo resource + environment labels.
type Client struct {
	baseURL string
	auth    kubeauth.Authorizer
	http    *requests.RetryableHTTPClient
}

// New builds a Client. BaseURL is required; callers that cannot resolve a
// kube API base leave the reader nil instead of calling New.
func New(cfg Config) (*Client, error) {
	if cfg.BaseURL == "" {
		return nil, fmt.Errorf("idpapp: Config.BaseURL is required")
	}
	inner := cfg.HTTPClient
	if inner == nil {
		tr, err := kubeauth.Transport(cfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("idpapp: %w", err)
		}
		inner = &http.Client{Transport: httpx.WrapTransport(tr)}
	} else if inner.Transport == nil {
		inner.Transport = httpx.WrapTransport(nil)
	}
	return &Client{
		baseURL: strings.TrimRight(cfg.BaseURL, "/"),
		auth:    kubeauth.NewAuthorizer(cfg.BearerToken, cfg.TokenFile),
		// One retry with short backoff: DeploymentState already polls; a hard
		// 5xx should surface for activity retry rather than stall the poll.
		http: requests.NewRetryableHTTPClient(inner, requests.RequestRetryConfig{
			RetryAttemptsMax: 1,
			RetryWaitMin:     10 * time.Millisecond,
			RetryWaitMax:     50 * time.Millisecond,
		}),
	}, nil
}

// FindByResource fetches the IDPApplication OpenChoreo rendered for
// resourceName in environment. (nil, nil) means none is in the cluster yet.
// More than one match is an error (the labels must uniquely identify the CR).
func (c *Client) FindByResource(ctx context.Context, resourceName, environment string) (*Application, error) {
	if c == nil {
		return nil, fmt.Errorf("idpapp: nil client")
	}
	if resourceName == "" || environment == "" {
		return nil, fmt.Errorf("idpapp: resourceName and environment are required")
	}
	q := url.Values{}
	q.Set("labelSelector", labelResource+"="+resourceName+","+labelEnvironment+"="+environment)
	path := listPath + "?" + q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return nil, fmt.Errorf("idpapp: build request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	auth, err := c.auth.Header()
	if err != nil {
		return nil, fmt.Errorf("idpapp: %w", err)
	}
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("idpapp: LIST %s: %w", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &HTTPError{StatusCode: resp.StatusCode, Path: path, Body: string(raw)}
	}
	var list idpAppList
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, fmt.Errorf("idpapp: decode %s: %w", path, err)
	}
	switch len(list.Items) {
	case 0:
		return nil, nil
	case 1:
		cr := list.Items[0]
		return &Application{
			RedirectURIs:       cr.Spec.RedirectURIs,
			Ready:              cr.Status.Ready,
			Generation:         cr.Metadata.Generation,
			ObservedGeneration: cr.Status.ObservedGeneration,
		}, nil
	default:
		return nil, fmt.Errorf("idpapp: %d IDPApplications match resource %q env %q", len(list.Items), resourceName, environment)
	}
}

// HTTPError is a non-2xx Kubernetes API response from FindByResource.
type HTTPError struct {
	StatusCode int
	Path       string
	Body       string
}

func (e *HTTPError) Error() string {
	if e == nil {
		return "idpapp: HTTP error"
	}
	return fmt.Sprintf("idpapp: LIST %s → %d: %s", e.Path, e.StatusCode, e.Body)
}

// IsNotFound reports a 404 from the Kubernetes API — the CRD is not served
// on this apiserver (control-plane on a split-plane install).
func IsNotFound(err error) bool {
	var he *HTTPError
	return errors.As(err, &he) && he.StatusCode == http.StatusNotFound
}

type idpAppList struct {
	Items []idpAppCR `json:"items"`
}

type idpAppCR struct {
	Metadata struct {
		Generation int64 `json:"generation"`
	} `json:"metadata"`
	Spec struct {
		RedirectURIs string `json:"redirectUris"`
	} `json:"spec"`
	Status struct {
		Ready              bool  `json:"ready"`
		ObservedGeneration int64 `json:"observedGeneration"`
	} `json:"status"`
}

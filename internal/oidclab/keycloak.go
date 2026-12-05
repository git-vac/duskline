package oidclab

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	Version          = "26.8.2"
	sessionClientID  = "duskline-session"
	resourceClientID = "duskline-resource"
	username         = "engineer"
	accessLifetime   = 120
	requestTimeout   = 3 * time.Second
	readinessTimeout = 90 * time.Second
)

type Config struct {
	URL, AdminUsername, AdminPassword string
	CallbackHost                      string
}

type clientCredentials struct{ id, secret string }

type provider struct {
	base   string
	client *http.Client
}

func newProvider(rawURL string) (provider, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") || u.Port() == "" {
		return provider{}, errors.New("set a plain HTTP loopback or Compose Keycloak origin")
	}
	ip := net.ParseIP(u.Hostname())
	if (ip == nil || !ip.IsLoopback()) && u.Host != "keycloak:8080" {
		return provider{}, errors.New("Keycloak origin must use a loopback IP or keycloak:8080 on the Compose network")
	}
	return provider{base: strings.TrimSuffix(u.String(), "/"), client: &http.Client{
		Timeout: requestTimeout,
		Transport: &http.Transport{
			DialContext: (&net.Dialer{Timeout: requestTimeout}).DialContext,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

// Request and response bodies can contain credentials. Only statuses and
// fixed diagnostics may leave the provider client.
func (p provider) call(ctx context.Context, method, path, bearer string, body any, dst any) (int, error) {
	var payload io.Reader
	var contentType string
	switch value := body.(type) {
	case nil:
	case url.Values:
		payload, contentType = strings.NewReader(value.Encode()), "application/x-www-form-urlencoded"
	default:
		data, err := json.Marshal(value)
		if err != nil {
			return 0, errors.New("cannot encode provider request")
		}
		payload, contentType = bytes.NewReader(data), "application/json"
	}
	req, err := http.NewRequestWithContext(ctx, method, p.base+path, payload)
	if err != nil {
		return 0, errors.New("cannot construct provider request")
	}
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	response, err := p.client.Do(req)
	if err != nil {
		return 0, errors.New("provider request failed or exceeded its deadline")
	}
	defer response.Body.Close()
	if dst != nil && (response.StatusCode == http.StatusOK || response.StatusCode == http.StatusBadRequest) {
		const maxJSON = 1 << 20
		data, err := io.ReadAll(io.LimitReader(response.Body, maxJSON+1))
		if err != nil || len(data) > maxJSON || json.Unmarshal(data, dst) != nil {
			return response.StatusCode, errors.New("provider response was missing, malformed, or too large")
		}
	}
	return response.StatusCode, nil
}

func requireHTTP(status, expected int, err error) error {
	if err != nil {
		return err
	}
	if status != expected {
		return fmt.Errorf("provider returned HTTP %d, expected %d", status, expected)
	}
	return nil
}

func realmPath(realm string) string { return "/realms/" + url.PathEscape(realm) }
func oidcPath(realm string) string  { return realmPath(realm) + "/protocol/openid-connect" }
func adminPath(realm string) string { return "/admin/realms/" + url.PathEscape(realm) }

func (p provider) discovery(ctx context.Context, realm string) error {
	var d struct {
		Issuer        string `json:"issuer"`
		Keys          string `json:"jwks_uri"`
		Introspection string `json:"introspection_endpoint"`
	}
	status, err := p.call(ctx, http.MethodGet, realmPath(realm)+"/.well-known/openid-configuration", "", nil, &d)
	if err := requireHTTP(status, http.StatusOK, err); err != nil {
		return err
	}
	if d.Issuer != p.base+realmPath(realm) || d.Keys != p.base+oidcPath(realm)+"/certs" ||
		d.Introspection != p.base+oidcPath(realm)+"/token/introspect" {
		return errors.New("provider discovery did not match the fixed local issuer and endpoint origins")
	}
	return nil
}

func (p provider) waitReady(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, readinessTimeout)
	defer cancel()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	for {
		last := p.discovery(ctx, "master")
		if last == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("master discovery not ready: %w", last)
		case <-tick.C:
		}
	}
}

type tokenResponse struct {
	Access  string `json:"access_token"`
	Refresh string `json:"refresh_token"`
	Error   string `json:"error"`
}

func (p provider) token(ctx context.Context, realm string, values url.Values) (tokenResponse, int, error) {
	var response tokenResponse
	status, err := p.call(ctx, http.MethodPost, oidcPath(realm)+"/token", "", values, &response)
	return response, status, err
}

func (p provider) loginAdmin(ctx context.Context, config Config) (string, error) {
	response, status, err := p.token(ctx, "master", url.Values{
		"grant_type": {"password"}, "client_id": {"admin-cli"},
		"username": {config.AdminUsername}, "password": {config.AdminPassword},
	})
	if err := requireHTTP(status, http.StatusOK, err); err != nil {
		return "", err
	}
	if response.Access == "" {
		return "", errors.New("local admin login returned no access token")
	}
	return response.Access, nil
}

func (p provider) verifyVersion(ctx context.Context, admin string) error {
	var info struct {
		System struct{ Version string } `json:"systemInfo"`
	}
	status, err := p.call(ctx, http.MethodGet, "/admin/serverinfo", admin, nil, &info)
	if err := requireHTTP(status, http.StatusOK, err); err != nil {
		return err
	}
	if info.System.Version != Version {
		return fmt.Errorf("the local provider must run Keycloak %s", Version)
	}
	return nil
}

type fixture struct {
	realm, userID, password string
	loginName, callbackURL  string
	controlPassword         string
	session, resource       clientCredentials
}

func newFixture(run string) fixture {
	return fixture{realm: "duskline-" + run, loginName: username, password: rand.Text(),
		session: clientCredentials{sessionClientID, rand.Text()}, resource: clientCredentials{resourceClientID, rand.Text()}}
}

func (p provider) create(ctx context.Context, admin string, f fixture) error {
	confidential := func(c clientCredentials, directGrant bool) map[string]any {
		return map[string]any{"clientId": c.id, "secret": c.secret, "protocol": "openid-connect", "enabled": true,
			"publicClient": false, "standardFlowEnabled": false, "directAccessGrantsEnabled": directGrant,
			"serviceAccountsEnabled": false, "optionalClientScopes": []string{}}
	}
	session := confidential(f.session, true)
	session["defaultClientScopes"] = []string{"basic"}
	session["protocolMappers"] = []map[string]any{{"name": "resource audience", "protocol": "openid-connect", "protocolMapper": "oidc-audience-mapper",
		"config": map[string]string{"included.client.audience": f.resource.id, "access.token.claim": "true", "introspection.token.claim": "true"}}}
	if f.callbackURL != "" {
		session["frontchannelLogout"] = false
		session["attributes"] = map[string]string{"backchannel.logout.url": f.callbackURL,
			"backchannel.logout.session.required": "true", "backchannel.logout.revoke.offline.tokens": "false"}
	}
	user := func(name, password string) map[string]any {
		return map[string]any{"username": name, "firstName": "Test", "lastName": "Engineer", "email": name + "@example.invalid",
			"emailVerified": true, "enabled": true, "credentials": []map[string]any{{"type": "password", "value": password, "temporary": false}}}
	}
	users := []map[string]any{user(f.loginName, f.password)}
	if f.controlPassword != "" {
		users = append(users, user(controlName, f.controlPassword))
	}
	realm := map[string]any{"realm": f.realm, "enabled": true, "sslRequired": "none", "defaultSignatureAlgorithm": "RS256",
		"accessTokenLifespan": accessLifetime, "ssoSessionIdleTimeout": 600, "ssoSessionMaxLifespan": 900, "revokeRefreshToken": false,
		"clients": []map[string]any{session, confidential(f.resource, false)}, "users": users}
	status, err := p.call(ctx, http.MethodPost, "/admin/realms", admin, realm, nil)
	return requireHTTP(status, http.StatusCreated, err)
}

func (p provider) userID(ctx context.Context, admin string, f fixture) (string, error) {
	var users []struct{ ID string }
	status, err := p.call(ctx, http.MethodGet, adminPath(f.realm)+"/users?username="+url.QueryEscape(f.loginName)+"&exact=true", admin, nil, &users)
	if err := requireHTTP(status, http.StatusOK, err); err != nil {
		return "", err
	}
	if len(users) != 1 || users[0].ID == "" {
		return "", errors.New("disposable realm did not contain exactly one fixture user")
	}
	return users[0].ID, nil
}

func (f fixture) userPath() string { return adminPath(f.realm) + "/users/" + url.PathEscape(f.userID) }

func (p provider) loginUser(ctx context.Context, f fixture) (tokenResponse, error) {
	response, status, err := p.token(ctx, f.realm, url.Values{
		"grant_type": {"password"}, "client_id": {f.session.id}, "client_secret": {f.session.secret},
		"scope": {"openid"}, "username": {f.loginName}, "password": {f.password},
	})
	if err := requireHTTP(status, http.StatusOK, err); err != nil {
		return tokenResponse{}, err
	}
	if response.Access == "" || response.Refresh == "" {
		return tokenResponse{}, errors.New("user login did not produce both token types")
	}
	return response, nil
}

package account

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
)

// AccountInfo is GET /v1/account: the signing computer's account and how it
// signs in. It is the account's owner's view; Email is never shown to anyone
// else.
type AccountInfo struct {
	AccountID string          `json:"account_id"`
	Login     string          `json:"login"`
	Methods   []AccountMethod `json:"methods"`
	// Available are the methods a person can add (the sign-in page's).
	Available []string `json:"available"`
}

// AccountMethod is one way an account signs in.
type AccountMethod struct {
	Method string `json:"method"`
	// Subject tells two methods of one provider apart (two email addresses);
	// for email it is the address.
	Subject   string `json:"subject"`
	Name      string `json:"name,omitempty"`
	Email     string `json:"email,omitempty"`
	AddedAtMS int64  `json:"added_at_ms"`
}

// RemoveMethodRequest is DELETE /v1/account/method.
type RemoveMethodRequest struct {
	Method  string `json:"method"`
	Subject string `json:"subject,omitempty"`
}

func (s *Service) accountInfo(account accountRecord, identities []identityRecord) AccountInfo {
	info := AccountInfo{AccountID: account.ID, Login: account.Login, Methods: []AccountMethod{}, Available: s.startMethods(true)}
	for _, identity := range identities {
		method := AccountMethod{Method: identity.Provider, Name: identity.Display, Email: identity.Email, AddedAtMS: identity.CreatedAtMS}
		// Provider ids of Google and Apple say nothing to a person and are
		// kept server side; an email method is its address.
		if identity.Provider == MethodEmail || identity.Provider == MethodGitHub || identity.Provider == "dev" {
			method.Subject = identity.Subject
		}
		info.Methods = append(info.Methods, method)
	}
	return info
}

func (s *Service) handleGetAccount(w http.ResponseWriter, r *http.Request) {
	account, identities, err := s.config.Store.accountIdentities(r.Context(), daemonKey(r))
	switch {
	case errors.Is(err, errNotFound):
		writeError(w, http.StatusNotFound, "no machine")
		return
	case err != nil:
		s.internalError(w, "load account", err)
		return
	case account.Disabled:
		writeError(w, http.StatusForbidden, "account disabled")
		return
	}
	writeJSON(w, http.StatusOK, s.accountInfo(account, identities))
}

func (s *Service) handleRemoveMethod(w http.ResponseWriter, r *http.Request) {
	var request RemoveMethodRequest
	if !decodeJSON(w, r, &request) {
		return
	}
	method := strings.TrimSpace(request.Method)
	subject := strings.TrimSpace(request.Subject)
	if method == MethodEmail {
		subject = normalizeEmail(subject)
	}
	removed, account, err := s.config.Store.removeIdentity(r.Context(), daemonKey(r), method, subject)
	switch {
	case errors.Is(err, errLastIdentity):
		writeError(w, http.StatusConflict, "last_method")
		return
	case errors.Is(err, errDisabled):
		writeError(w, http.StatusForbidden, "account disabled")
		return
	case errors.Is(err, errNotFound):
		writeError(w, http.StatusNotFound, "no such method")
		return
	case err != nil:
		s.internalError(w, "remove method", err)
		return
	}
	logger.Info("sign-in method removed", slog.String("account", account.ID), slog.String("method", method))
	s.notifyMethodChange(account.ID, false, method, removed.Email)
	_, identities, err := s.config.Store.accountIdentities(r.Context(), daemonKey(r))
	if err != nil {
		s.internalError(w, "load account", err)
		return
	}
	writeJSON(w, http.StatusOK, s.accountInfo(account, identities))
}

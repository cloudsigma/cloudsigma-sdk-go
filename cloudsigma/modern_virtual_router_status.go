package cloudsigma

import (
	"context"
	"encoding/json"
)

// ApplicationCatalogueRaw reads the router's application-control catalogue.
// It returns the raw object so fields not known to this SDK remain available.
func (s *ModernVirtualRouterService) ApplicationCatalogueRaw(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error) {
	return s.itemObject(ctx, id, "application-catalogue/")
}

// BackupsRaw reads configuration-backup information; it does not create or restore a backup.
func (s *ModernVirtualRouterService) BackupsRaw(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error) {
	return s.itemObject(ctx, id, "backups/")
}

// DomainFilteringReportRaw reads the domain-filtering report as an unmodified raw object.
func (s *ModernVirtualRouterService) DomainFilteringReportRaw(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error) {
	return s.itemObject(ctx, id, "domain-filtering/report/")
}

// HARaw reads high-availability status, not the HA reconcile operation.
func (s *ModernVirtualRouterService) HARaw(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error) {
	return s.itemObject(ctx, id, "ha/")
}

// IPSecCapabilitiesRaw reads the IPsec capability catalogue. A 503 remains an API error.
func (s *ModernVirtualRouterService) IPSecCapabilitiesRaw(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error) {
	return s.itemObject(ctx, id, "ipsec/capabilities/")
}

// IPSecStatusRaw reads an IPsec runtime observation without inferring tunnel health.
func (s *ModernVirtualRouterService) IPSecStatusRaw(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error) {
	return s.itemObject(ctx, id, "ipsec/status/")
}

// PolicyObjectsRaw reads the policy-object catalogue as raw JSON.
func (s *ModernVirtualRouterService) PolicyObjectsRaw(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error) {
	return s.itemObject(ctx, id, "policy-objects/")
}

// RoutingStatusRaw reads observed routing state; it does not infer traffic reachability.
func (s *ModernVirtualRouterService) RoutingStatusRaw(ctx context.Context, id string) (map[string]json.RawMessage, *Response, error) {
	return s.itemObject(ctx, id, "routing/status/")
}

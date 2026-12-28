package authz

import (
	"errors"
	"testing"
)

func TestGrantScopes_Validate(t *testing.T) {
	cases := []struct {
		name    string
		scopes  GrantScopes
		wantErr bool
	}{
		{"empty scopes rejected", GrantScopes{}, true},
		{"write without medicine or health rejected", GrantScopes{Schedule: true, Write: true}, true},
		{"edit without medicine or health rejected", GrantScopes{Schedule: true, Edit: true}, true},
		{"schedule only valid", GrantScopes{Schedule: true}, false},
		{"medicine + write valid", GrantScopes{Medicine: true, Write: true}, false},
		{"health + edit valid", GrantScopes{Health: true, Edit: true}, false},
		{"all scopes valid", AllScopes(), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.scopes.Validate()
			if tc.wantErr && !errors.Is(err, ErrInvalidScopes) {
				t.Fatalf("expected ErrInvalidScopes, got %v", err)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestGrantScopes_IsSubsetOf(t *testing.T) {
	parent := GrantScopes{Schedule: true, Medicine: true, Health: true, Write: true, Edit: false}
	if !(GrantScopes{Schedule: true, Medicine: true}).IsSubsetOf(parent) {
		t.Fatalf("expected smaller scope set to be subset")
	}
	if !parent.IsSubsetOf(parent) {
		t.Fatalf("expected equal scope set to be subset")
	}
	if (GrantScopes{Schedule: true, Edit: true}).IsSubsetOf(parent) {
		t.Fatalf("expected enabling edit=true to fail subset check")
	}
}

func TestGrantScopes_Satisfies(t *testing.T) {
	medViewOnly := GrantScopes{Medicine: true}
	if !medViewOnly.Satisfies(ScopeAnyRead) || !medViewOnly.Satisfies(ScopeViewMedicine) {
		t.Fatalf("expected medicine view-only to satisfy AnyRead and ViewMedicine")
	}
	if medViewOnly.Satisfies(ScopeOwnerOnly) || medViewOnly.Satisfies(ScopeViewHealth) || medViewOnly.Satisfies(ScopeWriteMedicine) || medViewOnly.Satisfies(ScopeEditMedicine) {
		t.Fatalf("medicine view-only must not satisfy owner/health/write/edit scopes")
	}

	medWrite := GrantScopes{Medicine: true, Write: true}
	if !medWrite.Satisfies(ScopeWriteMedicine) || medWrite.Satisfies(ScopeEditMedicine) || medWrite.Satisfies(ScopeWriteHealth) {
		t.Fatalf("unexpected Satisfies results for medWrite")
	}

	healthEdit := GrantScopes{Health: true, Edit: true}
	if !healthEdit.Satisfies(ScopeViewHealth) || !healthEdit.Satisfies(ScopeEditHealth) || healthEdit.Satisfies(ScopeWriteHealth) {
		t.Fatalf("unexpected Satisfies results for healthEdit")
	}

	if !(GrantScopes{Schedule: true}).Satisfies(ScopeViewSchedule) {
		t.Fatalf("expected schedule flag to satisfy ScopeViewSchedule")
	}
}

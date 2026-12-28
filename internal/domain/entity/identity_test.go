package entity

import (
	"context"
	"errors"
	"slices"
	"testing"
)

// The permission matrix of the plan (section 5.2): ✓ per role.
func TestRolePermissionMatrix(t *testing.T) {
	matrix := map[Permission][4]bool{ // viewer, operator, supervisor, admin
		PermRunsRead:              {true, true, true, true},
		PermSupervisionRead:       {true, true, true, true},
		PermPolicyRead:            {true, true, true, true},
		PermRunsStart:             {false, true, true, true},
		PermSupervisionActivate:   {false, true, true, true},
		PermSupervisionStop:       {false, true, true, true},
		PermSupervisionResume:     {false, true, true, true},
		PermSupervisionRetry:      {false, true, true, true},
		PermSupervisionContinue:   {false, true, true, true},
		PermSupervisionResolve:    {false, true, true, true},
		PermPolicyWrite:           {false, false, true, true},
		PermRemediationAuthorize:  {false, false, true, true},
		PermUsersRead:             {false, false, false, true},
		PermUsersManage:           {false, false, false, true},
		PermSessionsManage:        {false, false, false, true},
		PermSecurityAuditRead:     {false, false, false, true},
		PermCredentialsSelfManage: {true, true, true, true},
	}
	if len(matrix) != len(Permissions) {
		t.Fatalf("matrix covers %d of %d permissions", len(matrix), len(Permissions))
	}
	for permission, granted := range matrix {
		for i, role := range Roles {
			if role.Has(permission) != granted[i] {
				t.Errorf("%s has %s = %v, want %v", role, permission, role.Has(permission), granted[i])
			}
		}
	}
	if UserRole("owner").Permissions() != nil || UserRole("owner").Valid() {
		t.Fatal("unknown roles grant nothing")
	}
}

func TestUnknownPermissionIsNeverHeld(t *testing.T) {
	admin := Principal{Permissions: RoleAdmin.Permissions()}
	if admin.Can("github.branch_protection.bypass") || ValidPermission("github.branch_protection.bypass") {
		t.Fatal("no role can bypass branch protection or hold unknown permissions")
	}
}

func TestIntersectPermissions(t *testing.T) {
	got := IntersectPermissions(RoleViewer.Permissions(), []Permission{PermUsersManage, PermRunsRead, "bogus"})
	if !slices.Equal(got, []Permission{PermRunsRead}) {
		t.Fatalf("got %v", got)
	}
}

func TestPermittedCommandsFollowRoleAndState(t *testing.T) {
	viewer := Principal{Permissions: RoleViewer.Permissions()}
	operator := Principal{Permissions: RoleOperator.Permissions()}
	supervisor := Principal{Permissions: RoleSupervisor.Permissions()}
	approval := SupervisedExecution{Status: ExecutionPaused, Intervention: &Intervention{ID: "i", Reason: "approval_required",
		AvailableResolutions: []string{ResolutionRecheckApprove, ResolutionStop}}}
	corrective := SupervisedExecution{Status: ExecutionPaused, Intervention: &Intervention{ID: "i", Reason: "ci_failed",
		Details: map[string]string{"blockedAction": ActionFixAndRetry}, AvailableResolutions: []string{ResolutionRetry, ResolutionStop}}}
	revoked := SupervisedExecution{Status: ExecutionPaused, Intervention: &Intervention{ID: "i", Reason: CategoryAuthorizationRevoked,
		AvailableResolutions: []string{ResolutionRetry, ResolutionStop}}}
	cases := []struct {
		name      string
		execution SupervisedExecution
		who       Principal
		want      []string
	}{
		{"running viewer", SupervisedExecution{Status: ExecutionRunning}, viewer, []string{}},
		{"running operator", SupervisedExecution{Status: ExecutionRunning}, operator, []string{CommandStop}},
		{"waiting operator", SupervisedExecution{Status: ExecutionWaiting}, operator, []string{CommandStop}},
		{"approval viewer", approval, viewer, []string{}},
		{"approval operator", approval, operator, []string{CommandResume, CommandRetry, CommandResolve, CommandStop}},
		{"corrective operator", corrective, operator, []string{CommandStop}},
		{"corrective supervisor", corrective, supervisor, []string{CommandResume, CommandRetry, CommandResolve, CommandStop}},
		{"revoked operator", revoked, operator, []string{CommandStop}},
		{"failed operator", SupervisedExecution{Status: ExecutionFailed, CurrentStepID: "s"}, operator, []string{CommandRetry}},
		{"completed supervisor", SupervisedExecution{Status: ExecutionCompleted}, supervisor, []string{}},
	}
	for _, c := range cases {
		if got := PermittedCommands(c.who, c.execution); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	// Resolving with stop stays a stop; anything else needs the authority.
	if got := PermittedResolutions(operator, corrective); !slices.Equal(got, []string{ResolutionStop}) {
		t.Errorf("operator resolutions = %v", got)
	}
	if got := PermittedResolutions(viewer, approval); len(got) != 0 {
		t.Errorf("viewer resolutions = %v", got)
	}
}

func TestPrincipalContextAndLegacyPrincipals(t *testing.T) {
	if _, ok := PrincipalFrom(context.Background()); ok {
		t.Fatal("empty context has a principal")
	}
	local := LegacyPrincipal(LocalPrincipal)
	if local.Kind != PrincipalLocal || !local.Can(PermUsersManage) || local.Individual() {
		t.Fatalf("local = %+v", local)
	}
	if LegacyPrincipal("token:abc").Kind != PrincipalSharedToken {
		t.Fatal("token principal kind")
	}
	ctx := WithPrincipal(context.Background(), local)
	if p, ok := PrincipalFrom(ctx); !ok || p.ID != LocalPrincipal {
		t.Fatal("principal lost")
	}
	for id, kind := range map[string]PrincipalKind{"user:x": PrincipalUser, "local": PrincipalLocal, "token:1": PrincipalSharedToken, "supervisor": PrincipalSystem} {
		if PrincipalKindOf(id) != kind {
			t.Errorf("kind of %s", id)
		}
	}
	if !errors.Is(ErrPermissionDenied, ErrActionForbidden) || !errors.Is(ErrAccountDisabled, ErrSessionExpired) {
		t.Fatal("error wrapping")
	}
}

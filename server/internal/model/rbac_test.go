package model

import "testing"

func TestEffectiveRole(t *testing.T) {
	sys := func(name string) Role {
		return Role{Name: name, IsSystem: true, Permissions: SystemRolePermissions[name]}
	}
	custom := func(name string, perms ...string) Role { return Role{Name: name, Permissions: perms} }
	all := SystemRolePermissions[RoleAdmin]
	for name, c := range map[string]struct {
		roles []Role
		want  string
	}{
		"nothing":                         {nil, RoleMember},
		"admin":                           {[]Role{sys(RoleAdmin)}, RoleAdmin},
		"admin and viewer":                {[]Role{sys(RoleViewer), sys(RoleAdmin)}, RoleAdmin},
		"admin seeded before a new right": {[]Role{{Name: RoleAdmin, IsSystem: true, Permissions: all[1:]}}, RoleAdmin},
		"custom with everything":          {[]Role{custom("boss", all...)}, RoleAdmin},
		"custom called admin":             {[]Role{custom(RoleAdmin, PermAgentsRead)}, RoleMember},
		"one admin permission":            {[]Role{custom("org", PermOrgManage)}, RoleMember},
		"operator":                        {[]Role{sys(RoleOperator)}, RoleOperator},
		"operator and viewer":             {[]Role{sys(RoleViewer), sys(RoleOperator)}, RoleOperator},
		"viewer":                          {[]Role{sys(RoleViewer)}, RoleViewer},
		"finance and viewer":              {[]Role{sys(RoleViewer), sys(RoleFinance)}, RoleFinance},
		"viewer and custom":               {[]Role{sys(RoleViewer), custom("runner", PermAgentsExecute)}, RoleMember},
	} {
		if got := EffectiveRole(c.roles); got != c.want {
			t.Errorf("%s: %s, want %s", name, got, c.want)
		}
	}
}

package auth

// Data-plane RBAC roles, per docs/DEPLOYMENT_AND_SECURITY.md §7: a
// role is granted per-database (there is no cross-database role in
// this self-hosted-scope implementation — a cloud control plane would
// layer its own org/project-scoped roles on top, out of scope here).
//
// Role is stored as a free-form string (see CreateUser) so a caller
// could in principle pass something else, but these three are the
// only values Veyra's own authorization checks
// (internal/server/admin_http.go's RequireRole, used by Milestone 13's
// administrative API) actually understand; anything else is treated
// as having no granted permissions, not as an error, so a typo in a
// role name fails closed rather than silently granting access.
const (
	// RoleDBAdmin can perform schema/index/user management and every
	// administrative operation (internal/server/admin_http.go).
	RoleDBAdmin = "DBAdmin"
	// RoleReadWrite can perform ordinary CRUD data-plane operations but
	// not administrative ones.
	RoleReadWrite = "ReadWrite"
	// RoleReadOnly can only read data-plane documents.
	RoleReadOnly = "ReadOnly"
)

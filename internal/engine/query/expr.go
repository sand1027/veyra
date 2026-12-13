package query

import "veyra/internal/engine/document"

// CompareOp identifies a comparison operator in a filter document, per
// docs/QUERY_ENGINE_DESIGN.md §2. (Named CompareOp, not Operator, to
// avoid colliding with the physical-plan Operator interface in
// physical.go — "operator" means something different in each context:
// a comparison operator here, a pull-based execution node there.)
type CompareOp string

const (
	OpEq  CompareOp = "$eq"
	OpNe  CompareOp = "$ne"
	OpGt  CompareOp = "$gt"
	OpGte CompareOp = "$gte"
	OpLt  CompareOp = "$lt"
	OpLte CompareOp = "$lte"
	OpIn  CompareOp = "$in"
	OpNin CompareOp = "$nin"
)

// Expr is a node in the filter's expression tree, built by Parse and
// consumed by Evaluate.
type Expr interface {
	isExpr()
}

// AndExpr requires every clause to match.
type AndExpr struct{ Clauses []Expr }

// OrExpr requires at least one clause to match.
type OrExpr struct{ Clauses []Expr }

// NotExpr requires its inner expression to not match.
type NotExpr struct{ Expr Expr }

// ComparisonExpr compares the value at Field using Op against Value,
// for the scalar operators ($eq, $ne, $gt, $gte, $lt, $lte).
type ComparisonExpr struct {
	Field string
	Op    CompareOp
	Value document.Value
}

// InExpr implements $in (Negate=false) / $nin (Negate=true): the value
// at Field must be (or must not be) equal to one of Values, with
// array-element-match semantics per Evaluate's doc comment.
type InExpr struct {
	Field  string
	Values []document.Value
	Negate bool
}

func (AndExpr) isExpr()        {}
func (OrExpr) isExpr()         {}
func (NotExpr) isExpr()        {}
func (ComparisonExpr) isExpr() {}
func (InExpr) isExpr()         {}

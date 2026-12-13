package veyra

// Filter is a query or match filter, e.g.
//
//	veyra.Filter{"age": veyra.Gt(20), "status": "active"}
//
// Keys are field names (dotted paths address nested fields); a plain
// value means equality, and the operator constructors below (Gt, In,
// ...) build the "$op": value clauses internal/engine/query.Parse
// understands. Filter and M share a representation deliberately: a
// filter is just a document whose values happen to use "$"-prefixed
// operator keys.
type Filter map[string]interface{}

// M is a generic spec map, used where the wire protocol expects an
// arbitrary document — most commonly an aggregation stage's operand,
// e.g. veyra.M{"_id": "$country", "count": veyra.M{"$sum": 1}}.
type M map[string]interface{}

// Set is the set of fields an update assigns.
type Set map[string]interface{}

// Unset lists field names an update removes.
type Unset []string

// Pipeline is an ordered list of aggregation stages, each a
// single-key document naming the stage operator, e.g.
//
//	veyra.Pipeline{
//	    {"$match": veyra.Filter{"status": "active"}},
//	    {"$group": veyra.M{"_id": "$country", "count": veyra.M{"$sum": 1}}},
//	}
type Pipeline []M

// Comparison operator constructors for use as a Filter field's value.

func Eq(v interface{}) M  { return M{"$eq": v} }
func Ne(v interface{}) M  { return M{"$ne": v} }
func Gt(v interface{}) M  { return M{"$gt": v} }
func Gte(v interface{}) M { return M{"$gte": v} }
func Lt(v interface{}) M  { return M{"$lt": v} }
func Lte(v interface{}) M { return M{"$lte": v} }

// In matches any of values; Nin matches none of them.
func In(values ...interface{}) M  { return M{"$in": values} }
func Nin(values ...interface{}) M { return M{"$nin": values} }

// And/Or/Not build the corresponding logical combinators understood
// by internal/engine/query.Parse.
func And(filters ...Filter) M {
	list := make([]interface{}, len(filters))
	for i, f := range filters {
		list[i] = map[string]interface{}(f)
	}
	return M{"$and": list}
}

func Or(filters ...Filter) M {
	list := make([]interface{}, len(filters))
	for i, f := range filters {
		list[i] = map[string]interface{}(f)
	}
	return M{"$or": list}
}

func Not(f Filter) M { return M{"$not": map[string]interface{}(f)} }

// SortKey names one field to sort by, built with Asc/Desc.
type SortKey struct {
	Field      string
	Descending bool
}

// Asc builds an ascending SortKey for field.
func Asc(field string) SortKey { return SortKey{Field: field} }

// Desc builds a descending SortKey for field.
func Desc(field string) SortKey { return SortKey{Field: field, Descending: true} }

// Compound is a readability helper for building a multi-field sort or
// index key list: veyra.Compound(veyra.Asc("status"), veyra.Asc("createdAt")).
func Compound(keys ...SortKey) []SortKey { return keys }

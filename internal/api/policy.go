package api

import (
	"fmt"
	"sort"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

// operationPolicy is who may call an operation, as declared in the contract.
type operationPolicy struct {
	public bool   // x-public: true; no session needed
	role   string // x-role: the minimum role (ignored when public)
}

// roleRank orders roles: a user may call an operation when their rank is at
// least the operation's. Unknown roles rank 0 and so never pass.
var roleRank = map[string]int{"viewer": 1, "admin": 2}

// loadPolicies reads the access policy of every operation from the embedded
// contract and rejects a contract in which one is missing or contradictory.
func loadPolicies() (map[string]operationPolicy, error) {
	doc, err := GetSwagger()
	if err != nil {
		return nil, fmt.Errorf("load embedded OpenAPI spec: %w", err)
	}
	return policiesOf(doc)
}

// policiesOf derives the policies of doc, keyed by operation ID. Every
// operation must be exactly one of:
//   - public: `x-public: true`, no `security`, no `x-role`;
//   - protected: `security`, and `x-role` set to a known role.
//
// Anything else is an error, so a new route cannot silently be left open or
// unrestricted.
func policiesOf(doc *openapi3.T) (map[string]operationPolicy, error) {
	policies := map[string]operationPolicy{}
	var problems []string
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			name := fmt.Sprintf("%s %s (%s)", method, path, op.OperationID)
			public, _ := op.Extensions["x-public"].(bool)
			_, hasPublic := op.Extensions["x-public"]
			role, hasRole := op.Extensions["x-role"].(string)
			secured := op.Security != nil && len(*op.Security) > 0
			switch {
			case hasPublic && !public:
				problems = append(problems, name+": x-public must be true when present")
			case public && (secured || hasRole):
				problems = append(problems, name+": a public operation must not declare security or x-role")
			case public:
				policies[op.OperationID] = operationPolicy{public: true}
			case !secured:
				problems = append(problems, name+": needs `security`, or `x-public: true` if it is meant to be open")
			case !hasRole || roleRank[role] == 0:
				problems = append(problems, name+": needs `x-role: viewer` or `x-role: admin`")
			default:
				policies[op.OperationID] = operationPolicy{role: role}
			}
		}
	}
	if len(problems) > 0 {
		sort.Strings(problems)
		return nil, fmt.Errorf("OpenAPI access policy is incomplete:\n  %s", strings.Join(problems, "\n  "))
	}
	return policies, nil
}

// Package ns declares the namespace rules shared by Plateau services and controllers.
package ns

import "github.com/HoronLee/plateau/infra/k8s"

var (
	DevOps   = k8s.ProjectNsRule{Product: "devops", Prefix: "pdo"}
	DevOpsCI = k8s.ProjectNsRule{Product: "devops", Prefix: "pdoi"}
	DevOpsCD = k8s.ScopedNsRule{Product: "devops", Prefix: "pdod"}
)

package ns

import "github.com/HoronLee/plateau/infra/k8s"

var CloudRun = k8s.ProjectNsRule{Product: "cloudrun", Prefix: "pcr"}

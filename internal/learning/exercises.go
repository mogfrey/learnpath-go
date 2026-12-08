package learning

import "fmt"

// Exercise is one practical task and the check that proves it is done.
type Exercise struct {
	// Outcome is the plain, concrete result the learner works toward. It is
	// written to match Task; the UI leads with it and shows the skill second.
	Outcome   string
	Task      string
	PassCheck string
	// Generic is true when no hand-written exercise exists for the skill.
	Generic bool
	// MiniTasks are the exercise's checkable parts (setup, build, verify),
	// only when the checklist artifact supplied them. Starter and generic
	// exercises have none; nothing is made up for them.
	MiniTasks []MiniTask
}

// exercises are the hand-written starter set for the skills used by the
// preset goals. Keys are skills.json IDs. When the offline catalog
// (skills.enriched.json) is embedded, the app does not use them.
var exercises = map[int]Exercise{
	177: { // DevOps
		Outcome:   "Map how your Docker app gets to production",
		Task:      "Draw the delivery flow for one of your own Docker projects: commit, build, test, image push, deploy, observe. Mark which steps are manual today.",
		PassCheck: "Your diagram names every stage and you can point to one manual step you would automate first, and why.",
	},
	88: { // Kubernetes
		Outcome:   "Deploy your app on a local Kubernetes cluster",
		Task:      "Start a local cluster (kind or minikube), write a Deployment and a Service for an image you already build with Docker, and apply them with kubectl.",
		PassCheck: "kubectl get pods shows 2 ready replicas, the app answers through the Service, and deleting one pod brings a replacement up on its own.",
	},
	13: { // Docker
		Outcome:   "Package an app as a lean Docker image",
		Task:      "Write a multi-stage Dockerfile for a small app and run it with a mounted volume and an environment variable.",
		PassCheck: "The final image runs without build tools inside it and the container reads the variable and writes to the volume.",
	},
	204: { // Linux
		Outcome:   "Inspect a running service from the Linux shell",
		Task:      "On a Linux shell, find the process listening on a port, read its logs, and change a file's owner and permissions.",
		PassCheck: "You can do all three without searching for the commands, and explain what each permission bit you set means.",
	},
	152: { // Terraform
		Outcome:   "Create, change and destroy a resource with Terraform",
		Task:      "Write a Terraform configuration that creates a local resource (for example the local_file or docker provider), then change and destroy it.",
		PassCheck: "terraform plan shows exactly the change you expect, and terraform destroy leaves no resources behind.",
	},
	1183: { // GitHub Actions
		Outcome:   "Test and build your app on every push",
		Task:      "Add a workflow to a practice repository that runs tests and builds a Docker image on every push.",
		PassCheck: "A push with a failing test turns the run red and a fixed push turns it green.",
	},
	134: { // Grafana
		Outcome:   "Chart a live metric from your app in Grafana",
		Task:      "Run Grafana locally with a Prometheus data source and build one dashboard panel for a metric from your app or cluster.",
		PassCheck: "The panel updates when you generate load, and you can explain the query behind it.",
	},
	97: { // Bash
		Outcome:   "Write a Bash script that fails safely",
		Task:      "Write a Bash script that takes arguments, checks them, loops over files and exits non-zero on failure (set -euo pipefail).",
		PassCheck: "shellcheck reports no warnings and the script fails loudly when given a missing file.",
	},
	52: { // Golang
		Outcome:   "Build a tested Go command-line tool",
		Task:      "Write a Go command-line tool with a package, a table-driven test and error wrapping with fmt.Errorf and %w.",
		PassCheck: "go vet and go test ./... pass, and a wrapped error can be matched with errors.Is.",
	},
	377: { // REST API
		Outcome:   "Serve one resource over a REST API",
		Task:      "Design and implement three endpoints for one resource (list, get, create) with correct status codes and JSON errors.",
		PassCheck: "A request for a missing item returns 404 with a JSON body, and an invalid create returns 400.",
	},
	221: { // API
		Outcome:   "Write an API contract others can call from",
		Task:      "Write a short contract for a small API: resources, methods, request and response shapes, and error cases.",
		PassCheck: "Someone else could call your API from the contract alone without asking you a question.",
	},
	14: { // PostgreSQL
		Outcome:   "Store and join related data in PostgreSQL",
		Task:      "Run PostgreSQL in a container, create two related tables, and write a query that joins them with an index on the join column.",
		PassCheck: "EXPLAIN shows the index being used and the data survives a container restart.",
	},
	92: { // SQL
		Outcome:   "Answer questions about your data with SQL",
		Task:      "Write SELECT queries using JOIN, GROUP BY and a WHERE filter against a small sample dataset you create.",
		PassCheck: "Each query returns the result you predicted before running it.",
	},
	233: { // Git
		Outcome:   "Branch, merge and resolve a conflict with Git",
		Task:      "In a practice repository, create a branch, make two commits, resolve a deliberate merge conflict and merge back.",
		PassCheck: "git log --graph shows the branch and merge, and the conflict resolution keeps both changes.",
	},
}

// ExerciseFor returns the starter-set exercise for a skill. Skills without
// a hand-written exercise get a generic but still checkable one. The app
// plans with an injected Catalog instead (see PlanWith).
func ExerciseFor(id int, name string, lvl Level) Exercise {
	return starter.For(id, name, lvl)
}

func genericExercise(name string, lvl Level) Exercise {
	return Exercise{
		Task: fmt.Sprintf("Build the smallest working example that uses %s for one task from your current work, "+
			"and write three sentences on what it does at %s level.", name, lvl),
		PassCheck: fmt.Sprintf("The example runs from a clean checkout and you can explain each %s concept it uses.", name),
		Generic:   true,
		Outcome:   fmt.Sprintf("Use %s in a small working example", name),
	}
}

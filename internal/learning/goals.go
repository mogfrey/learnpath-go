package learning

// GoalKind is what the learner is aiming for, as listed in the brief.
type GoalKind string

// Goal kinds.
const (
	KindRole    GoalKind = "role"
	KindProject GoalKind = "project"
	KindStack   GoalKind = "new stack"
	// KindCustom is a goal the learner confirmed from their own description.
	KindCustom GoalKind = "custom"
)

// Target is a skill a goal needs, at a minimum level.
type Target struct {
	SkillID int   `json:"skill_id"`
	Level   Level `json:"level"`
}

// Goal is a named set of target skills. Targets reference skills.json IDs.
type Goal struct {
	ID    string
	Kind  GoalKind
	Title string
	// Short completes the roadmap heading "Your path to …".
	Short       string
	Description string
	Targets     []Target
}

// Skill IDs from skills.json used by the goal catalog.
const (
	skillDocker        = 13
	skillGit           = 233
	skillLinux         = 204
	skillKubernetes    = 88
	skillTerraform     = 152
	skillGitHubActions = 1183
	skillGrafana       = 134
	skillBash          = 97
	skillGolang        = 52
	skillRESTAPI       = 377
	skillPostgreSQL    = 14
)

// goals is a small hand-written catalog. It is synthetic example data for a
// personal project, not a real job description.
var goals = []Goal{
	{
		ID:          "k8s-stack",
		Kind:        KindStack,
		Title:       "Run my containers on Kubernetes",
		Short:       "Kubernetes",
		Description: "Move from running containers with Docker to deploying them on a Kubernetes cluster.",
		Targets: []Target{
			{skillDocker, Intermediate},
			{skillLinux, Beginner},
			{skillKubernetes, Intermediate},
		},
	},
	{
		ID:          "platform-role",
		Kind:        KindRole,
		Title:       "Platform engineer",
		Short:       "platform engineering",
		Description: "Own the path from commit to a monitored Kubernetes deployment.",
		Targets: []Target{
			{skillKubernetes, Intermediate},
			{skillTerraform, Beginner},
			{skillGitHubActions, Beginner},
			{skillGrafana, Beginner},
			{skillBash, Intermediate},
			{skillDocker, Intermediate},
		},
	},
	{
		ID:          "go-api-project",
		Kind:        KindProject,
		Title:       "Ship a Go REST service",
		Short:       "a Go REST service",
		Description: "Build, containerise and version a small REST API in Go backed by PostgreSQL.",
		Targets: []Target{
			{skillGolang, Intermediate},
			{skillRESTAPI, Intermediate},
			{skillPostgreSQL, Beginner},
			{skillDocker, Beginner},
			{skillGit, Beginner},
		},
	},
}

// Goals returns the goal catalog in display order.
func Goals() []Goal { return goals }

// GoalByID finds a goal in the catalog.
func GoalByID(id string) (Goal, bool) {
	for _, g := range goals {
		if g.ID == id {
			return g, true
		}
	}
	return Goal{}, false
}

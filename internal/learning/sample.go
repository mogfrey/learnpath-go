package learning

// SampleProfile is the synthetic hero learner used by the demo: someone who
// uses Docker day to day and wants to learn Kubernetes. It is example data
// for a personal project and describes no real person.
func SampleProfile() Profile {
	return Profile{
		Name:            "Sample learner",
		YearsExperience: 4,
		Skills: []SkillLevel{
			{SkillID: skillDocker, Level: Intermediate},
			{SkillID: skillLinux, Level: Intermediate},
			{SkillID: skillGit, Level: Advanced},
			{SkillID: skillBash, Level: Beginner},
		},
		GoalID: "k8s-stack",
	}
}

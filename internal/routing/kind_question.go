package routing

import "github.com/fpresta0607/code-goblins/internal/decide"

// KindQuestion is the task-kind question goblins decide asks a small model:
// which one of the classes Classify's keyword rules choose from a brief's ask
// is this, with the rules as its fall-back when it abstains (#3034). It is
// asked about AskText of the brief, the same words the rules read.
func KindQuestion() decide.Question {
	return decide.Question{
		Use: "kind",
		Instructions: "You read the ask of one task brief for a software fleet, with its boilerplate, code spans and paths left out, and say which kind of work it asks for. " +
			"Judge what the task must do, not every subject it names in passing: a brief that says to keep a security check green is not security work.",
		Options: []decide.Option{
			{Value: string(Implementation), Meaning: "build or change a feature, a command or a behavior to an ask that says what it should do"},
			{Value: string(Debug), Meaning: "find and fix a bug, a regression, a crash or a failing check whose cause is not yet known"},
			{Value: string(Scout), Meaning: "investigate, audit, measure or research, and report what was found, with no change to ship"},
			{Value: string(Mechanical), Meaning: "a narrow change that needs no design: a rename, typos, or documentation only"},
			{Value: string(Review), Meaning: "review a pull request, a diff or a branch someone else wrote"},
			{Value: string(Verification), Meaning: "independently verify or validate work another task finished"},
			{Value: string(Architecture), Meaning: "decide or change how parts of the system fit together across modules"},
			{Value: string(Migration), Meaning: "move data, a schema, a store or a platform to a new form"},
			{Value: string(Deployment), Meaning: "deploy, release or redeploy a service"},
			{Value: string(Security), Meaning: "work on secrets, authentication, permissions or a vulnerability"},
			{Value: string(Rescue), Meaning: "rescue or salvage stalled, broken or abandoned work"},
		},
	}
}

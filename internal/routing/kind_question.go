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
			{Value: string(Security), Meaning: "work on secrets, authentication, permissions, payments or a vulnerability"},
			{Value: string(Rescue), Meaning: "rescue or salvage stalled, broken or abandoned work"},
		},
	}
}

// ClassifyAsking reads a brief as Classify does and asks which kind of task it
// is too, with ask, which puts KindQuestion to the small model about AskText
// of the brief. An answer replaces the rules' class and the risk that goes
// with it, and no answer, below the floor or on any failure, leaves the
// rules' reading as it is. The rules' complexity and verification reading
// stay either way. The Delivery kind decides as in Classify: a Delivery
// kind of scout is scout, so nothing is asked and the answer is the zero
// Answer, and any other Delivery kind is never scout, so a scout answer for
// it abstains with the kind as its reason.
func ClassifyAsking(brief string, ask func(question decide.Question, state string) decide.Answer) (Assessment, decide.Answer) {
	assessment := Classify(brief)
	kind := deliveryKind(brief)
	if kind == "scout" {
		return assessment, decide.Answer{}
	}
	answer := ask(KindQuestion(), AskText(brief))
	if answer.Outcome != decide.Answered {
		return assessment, answer
	}
	if kind != "" && answer.Value == string(Scout) {
		answer.Outcome, answer.Value, answer.Reason = decide.Abstained, "", "delivery kind "+kind
		return assessment, answer
	}
	assessment.Class, assessment.Risk = TaskClass(answer.Value), "normal"
	switch assessment.Class {
	case Security, Migration, Architecture, Rescue:
		assessment.Risk = "high"
	}
	return assessment, answer
}

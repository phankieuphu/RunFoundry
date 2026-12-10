package entity

type Pipeline struct {
	ID        int
	Name      string
	Status    string
	Workflows []PiplienWorkflow
}

type PiplienWorkflow struct {
	WorkflowID int
	Step       int
	Status     string
	Params     []string
}

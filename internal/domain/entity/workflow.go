package entity

type Workflow struct {
	ID        int
	Providers []string
	Commands  []int
	Params    []string
	Workflow  []WorkflowStep
}

type WorkflowStep struct {
	ProviderID string
	CommandID  int
	Params     []string
	NextStep   *WorkflowStep
	Parrallel  []*WorkflowStep
}

type WorkflowParams struct {
	Type  string // data type
	Value string
	Name  string
}

package services

import "ai-workflow-runner/internal/domain/ports"

type WorkflowService struct {
	Providers []ports.Provider
}

func NewWorkflowService() {

}

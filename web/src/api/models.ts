import { apiRequest } from './client'

export interface AIModel {
  id: string
  name: string
  provider: string
  available: boolean
  isDefault: boolean
  capabilities: string[]
  unavailableReason?: string
}

export interface ModelPreference {
  modelId: string | null
  updatedAt: string | null
}

export interface ModelsResponse {
  models: AIModel[]
}

export async function getModels(signal?: AbortSignal): Promise<AIModel[]> {
  const response = await apiRequest<ModelsResponse>('GET', '/models', undefined, signal)
  return Array.isArray(response?.models) ? response.models : []
}

export function getModelPreference(signal?: AbortSignal): Promise<ModelPreference> {
  return apiRequest<ModelPreference>('GET', '/preferences/model', undefined, signal)
}

export function setModelPreference(modelId: string, signal?: AbortSignal): Promise<ModelPreference> {
  return apiRequest<ModelPreference>('PUT', '/preferences/model', { modelId }, signal)
}

export const modelsApi = {
  getModels,
  getModelPreference,
  setModelPreference,
}

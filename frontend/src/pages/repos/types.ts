import type { ExecutionScheme, Subsystem } from '../../types'

export interface Repo {
  id: number
  name: string
  subsystem_id?: number
  subsystem?: Subsystem
  service_group: string
  owner_name: string
  is_active: boolean
  http_url?: string
  webhook_registered?: boolean
  schemes?: ExecutionScheme[]
}

export interface PagedResult {
  items: Repo[]
  total: number
  page: number
  page_size: number
}

export interface ProductFilterOption {
  id: number
  identifier: string
  name: string
}

export interface SubsystemFilterOption {
  id: number
  parent_id?: number | null
  identifier: string
  name: string
  product_name?: string
}

export interface FilterOptions {
  service_groups: string[]
  owner_names: string[]
  products?: ProductFilterOption[]
  subsystems?: SubsystemFilterOption[]
}

export interface ReposProps {
  isAdmin?: boolean
  onAddScheme: (repo: Repo) => void
  onEditScheme: (scheme: ExecutionScheme) => void
  onDeleteScheme: (id: number) => void
  token: string | null
  apiBase: string
  schemeUpdateKey?: number
}

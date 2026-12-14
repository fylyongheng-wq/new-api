/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import { api } from '@/lib/api'

export type CNYPlanPayload = {
  title: string
  price: string
  budget: string
  duration_unit: string
  duration_value: number
  custom_seconds: number
  reset_period: string
  reset_seconds: number
  enabled: boolean
  max_purchases: number
  allow_wallet_excess: boolean
}

export type CNYPlanRecord = CNYPlanPayload & {
  id: number
  currency: 'CNY'
}

type CNYPlanListResponse = {
  success: boolean
  message?: string
  data?: CNYPlanRecord[]
}

export async function listCNYPlans(): Promise<CNYPlanRecord[]> {
  const response = await api.get<CNYPlanListResponse>(
    '/api/subscription/admin/cny/plans'
  )
  return response.data.data ?? []
}

export async function createCNYPlan(payload: CNYPlanPayload): Promise<void> {
  await api.post('/api/subscription/admin/cny/plans', payload)
}

export async function updateCNYPlan(
  id: number,
  payload: CNYPlanPayload
): Promise<void> {
  await api.put(`/api/subscription/admin/cny/plans/${id}`, payload)
}

export async function deleteCNYPlan(id: number): Promise<void> {
  await api.delete(`/api/subscription/admin/cny/plans/${id}`)
}

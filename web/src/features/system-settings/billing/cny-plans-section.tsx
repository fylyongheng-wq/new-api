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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Switch } from '@/components/ui/switch'
import { handleServerError } from '@/lib/handle-server-error'

import { SettingsSection } from '../components/settings-section'
import {
  createCNYPlan,
  deleteCNYPlan,
  listCNYPlans,
  updateCNYPlan,
  type CNYPlanPayload,
  type CNYPlanRecord,
} from './cny-plans-api'

const DURATION_UNITS = ['hour', 'day', 'month', 'year'] as const
const RESET_PERIODS = ['never', 'daily', 'weekly', 'monthly'] as const

const PLAN_QUERY_KEY = ['cny-admin-plans'] as const

const emptyDraft: CNYPlanPayload = {
  title: '',
  price: '',
  budget: '',
  duration_unit: 'month',
  duration_value: 1,
  custom_seconds: 0,
  reset_period: 'monthly',
  reset_seconds: 0,
  enabled: true,
  max_purchases: 0,
  allow_wallet_excess: false,
}

function toDraft(plan: CNYPlanRecord): CNYPlanPayload {
  return {
    title: plan.title,
    price: plan.price,
    budget: plan.budget,
    duration_unit: plan.duration_unit,
    duration_value: plan.duration_value,
    custom_seconds: plan.custom_seconds,
    reset_period: plan.reset_period,
    reset_seconds: plan.reset_seconds,
    enabled: plan.enabled,
    max_purchases: plan.max_purchases,
    allow_wallet_excess: plan.allow_wallet_excess,
  }
}

function CNYPlanFields(props: {
  idPrefix: string
  values: CNYPlanPayload
  onChange: (patch: Partial<CNYPlanPayload>) => void
}) {
  const { t } = useTranslation()

  return (
    <div className='grid gap-3 sm:grid-cols-2'>
      <div className='flex flex-col gap-1.5 sm:col-span-2'>
        <Label htmlFor={`${props.idPrefix}-title`}>{t('Plan Title')}</Label>
        <Input
          id={`${props.idPrefix}-title`}
          value={props.values.title}
          onChange={(event) => props.onChange({ title: event.target.value })}
          autoComplete='off'
        />
      </div>
      <div className='flex flex-col gap-1.5'>
        <Label htmlFor={`${props.idPrefix}-price`}>{t('Price (CNY)')}</Label>
        <Input
          id={`${props.idPrefix}-price`}
          value={props.values.price}
          onChange={(event) => props.onChange({ price: event.target.value })}
          inputMode='decimal'
          autoComplete='off'
        />
      </div>
      <div className='flex flex-col gap-1.5'>
        <Label htmlFor={`${props.idPrefix}-budget`}>{t('Budget (CNY)')}</Label>
        <Input
          id={`${props.idPrefix}-budget`}
          value={props.values.budget}
          onChange={(event) => props.onChange({ budget: event.target.value })}
          inputMode='decimal'
          autoComplete='off'
        />
      </div>
      <div className='flex flex-col gap-1.5'>
        <Label htmlFor={`${props.idPrefix}-duration-unit`}>
          {t('Duration')}
        </Label>
        <Select
          items={DURATION_UNITS.map((unit) => ({
            value: unit,
            label: t(unit[0].toUpperCase() + unit.slice(1)),
          }))}
          value={props.values.duration_unit}
          onValueChange={(value) => {
            if (value) props.onChange({ duration_unit: value })
          }}
        >
          <SelectTrigger id={`${props.idPrefix}-duration-unit`}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false}>
            <SelectGroup>
              {DURATION_UNITS.map((unit) => (
                <SelectItem key={unit} value={unit}>
                  {t(unit[0].toUpperCase() + unit.slice(1))}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      </div>
      <div className='flex flex-col gap-1.5'>
        <Label htmlFor={`${props.idPrefix}-duration-value`}>
          {t('Duration Value')}
        </Label>
        <Input
          id={`${props.idPrefix}-duration-value`}
          type='number'
          min={1}
          value={props.values.duration_value}
          onChange={(event) =>
            props.onChange({ duration_value: Number(event.target.value) })
          }
        />
      </div>
      <div className='flex flex-col gap-1.5'>
        <Label htmlFor={`${props.idPrefix}-reset-period`}>
          {t('Reset Period')}
        </Label>
        <Select
          items={RESET_PERIODS.map((period) => ({
            value: period,
            label: t(period[0].toUpperCase() + period.slice(1)),
          }))}
          value={props.values.reset_period}
          onValueChange={(value) => {
            if (value) props.onChange({ reset_period: value })
          }}
        >
          <SelectTrigger id={`${props.idPrefix}-reset-period`}>
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false}>
            <SelectGroup>
              {RESET_PERIODS.map((period) => (
                <SelectItem key={period} value={period}>
                  {t(period[0].toUpperCase() + period.slice(1))}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      </div>
      <div className='flex flex-col gap-1.5'>
        <Label htmlFor={`${props.idPrefix}-max-purchases`}>
          {t('Purchase Limit')}
        </Label>
        <Input
          id={`${props.idPrefix}-max-purchases`}
          type='number'
          min={0}
          value={props.values.max_purchases}
          onChange={(event) =>
            props.onChange({ max_purchases: Number(event.target.value) })
          }
        />
      </div>
      <div className='flex items-center justify-between gap-4 sm:col-span-2'>
        <Label htmlFor={`${props.idPrefix}-enabled`}>{t('Enabled')}</Label>
        <Switch
          id={`${props.idPrefix}-enabled`}
          checked={props.values.enabled}
          onCheckedChange={(checked) => props.onChange({ enabled: checked })}
        />
      </div>
      <div className='flex items-center justify-between gap-4 sm:col-span-2'>
        <Label htmlFor={`${props.idPrefix}-wallet-excess`}>
          {t('Allow wallet to cover overage')}
        </Label>
        <Switch
          id={`${props.idPrefix}-wallet-excess`}
          checked={props.values.allow_wallet_excess}
          onCheckedChange={(checked) =>
            props.onChange({ allow_wallet_excess: checked })
          }
        />
      </div>
    </div>
  )
}

function CNYPlanCard(props: {
  plan?: CNYPlanRecord
  onClose?: () => void
}) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [values, setValues] = useState<CNYPlanPayload>(() =>
    props.plan ? toDraft(props.plan) : emptyDraft
  )
  const planId = props.plan?.id ?? 0

  const invalidate = () =>
    queryClient.invalidateQueries({ queryKey: PLAN_QUERY_KEY })

  const save = useMutation({
    mutationFn: async () => {
      if (planId) {
        await updateCNYPlan(planId, values)
        return
      }
      await createCNYPlan(values)
    },
    onSuccess: () => {
      void invalidate()
      props.onClose?.()
    },
    onError: (error) => handleServerError(error, t('Failed to save plan')),
  })

  const remove = useMutation({
    mutationFn: () => deleteCNYPlan(planId),
    onSuccess: () => void invalidate(),
    onError: (error) => handleServerError(error, t('Failed to delete plan')),
  })

  return (
    <div className='flex flex-col gap-4 rounded-md border p-4'>
      <CNYPlanFields
        idPrefix={`cny-plan-${planId || 'new'}`}
        values={values}
        onChange={(patch) => setValues((current) => ({ ...current, ...patch }))}
      />
      <div className='flex flex-wrap items-center justify-end gap-2'>
        {planId ? (
          <Button
            type='button'
            size='sm'
            variant='outline'
            onClick={() => remove.mutate()}
            disabled={remove.isPending || save.isPending}
          >
            {t('Delete')}
          </Button>
        ) : null}
        {props.onClose ? (
          <Button
            type='button'
            size='sm'
            variant='ghost'
            onClick={props.onClose}
            disabled={save.isPending}
          >
            {t('Cancel')}
          </Button>
        ) : null}
        <Button
          type='button'
          size='sm'
          onClick={() => save.mutate()}
          disabled={save.isPending || remove.isPending}
        >
          {planId ? t('Save') : t('Create')}
        </Button>
      </div>
    </div>
  )
}

export function CNYPlansSection() {
  const { t } = useTranslation()
  const [creating, setCreating] = useState(false)
  const { data: plans, isLoading, isError, refetch } = useQuery({
    queryKey: PLAN_QUERY_KEY,
    queryFn: listCNYPlans,
  })

  return (
    <SettingsSection title={t('CNY Subscription Plans')}>
      <div className='flex flex-col gap-4'>
        <p className='text-muted-foreground text-sm'>
          {t('Plans are priced in RMB and paid from the CNY wallet balance.')}
        </p>
        {isLoading ? <p className='text-muted-foreground text-sm'>{t('Loading...')}</p> : null}
        {isError ? (
          <div className='flex items-center gap-3'>
            <span className='text-destructive text-sm'>
              {t('Failed to load plans')}
            </span>
            <Button
              type='button'
              size='sm'
              variant='outline'
              onClick={() => void refetch()}
            >
              {t('Retry')}
            </Button>
          </div>
        ) : null}
        {(plans ?? []).map((plan) => (
          <CNYPlanCard key={plan.id} plan={plan} />
        ))}
        {creating ? (
          <CNYPlanCard onClose={() => setCreating(false)} />
        ) : (
          <div>
            <Button
              type='button'
              size='sm'
              variant='outline'
              onClick={() => setCreating(true)}
            >
              {t('Add Plan')}
            </Button>
          </div>
        )}
      </div>
    </SettingsSection>
  )
}

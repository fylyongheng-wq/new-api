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
import { zodResolver } from '@hookform/resolvers/zod'
import {
  keepPreviousData,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import { useState } from 'react'
import { Controller, useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table'
import { formatDuration } from '@/features/subscriptions/lib'
import { formatRecordedCNYAmount } from '@/lib/currency'
import { handleServerError } from '@/lib/handle-server-error'
import { createServerError } from '@/lib/server-error-message'

import {
  getCNYSubscriptionPlans,
  getCNYWallet,
  isApiSuccess,
  purchaseCNYSubscription,
  requestCNYPayment,
} from '../api'
import { formatTimestamp, getStatusConfig } from '../lib/billing'
import { submitPaymentForm } from '../lib/payment'
import type { CNYSubscriptionPlanData, CNYWalletData } from '../types'

const paymentSchema = z.object({
  amount: z
    .string()
    .regex(/^\d{1,11}(?:\.\d{1,2})?$/)
    .refine((value) => /[1-9]/.test(value)),
  payment_method: z.string().min(1),
})
type Payment = z.infer<typeof paymentSchema>

export function CNYWallet() {
  const { t } = useTranslation()
  const [page, setPage] = useState(1)
  const query = useQuery({
    queryKey: ['wallet', 'cny', page],
    placeholderData: keepPreviousData,
    queryFn: async () => {
      const response = await getCNYWallet(page)
      if (!response.success || !response.data) throw createServerError(response)
      return response.data
    },
  })

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Wallet')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <Button
          variant='outline'
          disabled={query.isFetching}
          onClick={() => void query.refetch()}
        >
          {t('Refresh')}
        </Button>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        {query.isPending && <LoadingState />}
        {query.isError && <ErrorState onRetry={() => void query.refetch()} />}
        {query.data && (
          <div className='grid gap-4'>
            <Card>
              <CardHeader>
                <CardTitle>{t('Current Balance')}</CardTitle>
              </CardHeader>
              <CardContent className='text-2xl font-semibold tabular-nums'>
                {formatRecordedCNYAmount(query.data.balance)}
              </CardContent>
            </Card>
            {query.data.enable_online_topup &&
              query.data.pay_methods.length > 0 && (
                <CNYRecharge wallet={query.data} />
              )}
            <CNYSubscriptionPlans />
            <Card>
              <CardHeader>
                <CardTitle>{t('Billing History')}</CardTitle>
              </CardHeader>
              <CardContent>
                {query.data.topups.items.length === 0 ? (
                  <p className='text-muted-foreground text-sm'>
                    {t('No billing records found')}
                  </p>
                ) : (
                  <Table>
                    <TableHeader>
                      <TableRow>
                        <TableHead>{t('Order')}</TableHead>
                        <TableHead>{t('Amount')}</TableHead>
                        <TableHead>{t('Status')}</TableHead>
                        <TableHead>{t('Created At')}</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {query.data.topups.items.map((order) => {
                        const status = getStatusConfig(order.status)
                        return (
                          <TableRow key={order.trade_no}>
                            <TableCell>{order.trade_no}</TableCell>
                            <TableCell className='tabular-nums'>
                              {formatRecordedCNYAmount(order.amount)}
                            </TableCell>
                            <TableCell>
                              <StatusBadge variant={status.variant}>
                                {t(status.label)}
                              </StatusBadge>
                            </TableCell>
                            <TableCell>
                              {formatTimestamp(order.created_at)}
                            </TableCell>
                          </TableRow>
                        )
                      })}
                    </TableBody>
                  </Table>
                )}
                {query.data.topups.total > query.data.topups.page_size && (
                  <div className='mt-4 flex justify-end gap-2'>
                    <Button
                      variant='outline'
                      disabled={page <= 1 || query.isFetching}
                      onClick={() => setPage(page - 1)}
                    >
                      {t('Previous')}
                    </Button>
                    <Button
                      variant='outline'
                      disabled={
                        page * query.data.topups.page_size >=
                          query.data.topups.total || query.isFetching
                      }
                      onClick={() => setPage(page + 1)}
                    >
                      {t('Next')}
                    </Button>
                  </div>
                )}
              </CardContent>
            </Card>
          </div>
        )}
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}

function CNYRecharge(props: { wallet: CNYWalletData }) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [pending, setPending] = useState<Payment | null>(null)
  const form = useForm<Payment>({
    defaultValues: {
      amount: '',
      payment_method: props.wallet.pay_methods[0]?.type ?? '',
    },
    resolver: zodResolver(paymentSchema),
  })
  const payment = useMutation({
    mutationFn: async (input: Payment) => {
      const response = await requestCNYPayment(input)
      if (!isApiSuccess(response) || !response.data || !response.url) {
        throw createServerError(response)
      }
      return { url: response.url, fields: response.data }
    },
    onSuccess: ({ url, fields }) => {
      submitPaymentForm(url, fields)
      setPending(null)
      void queryClient.invalidateQueries({ queryKey: ['wallet', 'cny'] })
    },
    onError: (error) => handleServerError(error, t('Payment request failed')),
  })
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Top-up')}</CardTitle>
      </CardHeader>
      <CardContent>
        <form
          className='grid gap-4 sm:grid-cols-2'
          onSubmit={form.handleSubmit(setPending)}
        >
          <div className='space-y-2'>
            <Label htmlFor='cny-amount'>{t('Amount')} (CNY)</Label>
            <Input
              id='cny-amount'
              inputMode='decimal'
              aria-invalid={!!form.formState.errors.amount}
              aria-describedby='cny-minimum'
              {...form.register('amount')}
            />
            <p id='cny-minimum' className='text-muted-foreground text-sm'>
              {form.formState.errors.amount
                ? t('Invalid parameters')
                : t('Minimum {{amount}}', {
                    amount: formatRecordedCNYAmount(props.wallet.min_topup),
                  })}
            </p>
          </div>
          <div className='space-y-2'>
            <Label htmlFor='cny-payment-method'>{t('Payment Method')}</Label>
            <Controller
              name='payment_method'
              control={form.control}
              render={({ field }) => (
                <Select value={field.value} onValueChange={field.onChange}>
                  <SelectTrigger id='cny-payment-method'>
                    <SelectValue>
                      {
                        props.wallet.pay_methods.find(
                          (method) => method.type === field.value
                        )?.name
                      }
                    </SelectValue>
                  </SelectTrigger>
                  <SelectContent>
                    {props.wallet.pay_methods.map((method) => (
                      <SelectItem key={method.type} value={method.type}>
                        {method.name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              )}
            />
          </div>
          <Button type='submit' className='w-fit' disabled={payment.isPending}>
            {t('Continue')}
          </Button>
        </form>
        <ConfirmDialog
          open={pending !== null}
          onOpenChange={(open) => {
            if (!open && !payment.isPending) setPending(null)
          }}
          title={t('Confirm Payment')}
          desc={
            <span className='tabular-nums'>
              {pending && formatRecordedCNYAmount(pending.amount)}
            </span>
          }
          isLoading={payment.isPending}
          handleConfirm={() => {
            if (pending) payment.mutate(pending)
          }}
        />
      </CardContent>
    </Card>
  )
}

function CNYSubscriptionPlans() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [pending, setPending] = useState<{
    plan: CNYSubscriptionPlanData
    orderId: string
  } | null>(null)
  const plans = useQuery({
    queryKey: ['subscription-plans', 'cny'],
    queryFn: async () => {
      const response = await getCNYSubscriptionPlans()
      if (!response.success || !response.data) throw createServerError(response)
      return response.data
    },
  })
  const purchase = useMutation({
    mutationFn: async (order: NonNullable<typeof pending>) => {
      const response = await purchaseCNYSubscription(
        order.plan.id,
        order.orderId
      )
      if (!response.success) throw createServerError(response)
    },
    onSuccess: () => {
      setPending(null)
      void queryClient.invalidateQueries({ queryKey: ['wallet', 'cny'] })
    },
    onError: (error) => handleServerError(error),
  })

  if (plans.isError) return <ErrorState onRetry={() => void plans.refetch()} />
  if (!plans.data?.length) return null

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Subscription Plans')}</CardTitle>
      </CardHeader>
      <CardContent className='grid gap-3'>
        {plans.data.map((plan) => (
          <div
            key={plan.id}
            className='flex flex-wrap items-center justify-between gap-3 rounded-lg border p-3'
          >
            <div className='space-y-1'>
              <p className='font-medium'>{plan.title}</p>
              <p className='text-muted-foreground text-sm'>
                {formatDuration(plan, t)} · {t('Quota')}{' '}
                {plan.budget === '0.00000000'
                  ? t('Unlimited')
                  : formatRecordedCNYAmount(plan.budget)}
              </p>
            </div>
            <div className='flex items-center gap-3'>
              <span className='font-medium tabular-nums'>
                {formatRecordedCNYAmount(plan.price)}
              </span>
              <Button
                variant='outline'
                onClick={() =>
                  setPending({ plan, orderId: crypto.randomUUID() })
                }
              >
                {t('Pay with Balance')}
              </Button>
            </div>
          </div>
        ))}
        <ConfirmDialog
          open={pending !== null}
          onOpenChange={(open) => {
            if (!open && !purchase.isPending) setPending(null)
          }}
          title={t('Purchase Subscription')}
          desc={
            <span>
              {pending?.plan.title}{' '}
              {pending && formatRecordedCNYAmount(pending.plan.price)}
            </span>
          }
          isLoading={purchase.isPending}
          handleConfirm={() => {
            if (pending) purchase.mutate(pending)
          }}
        />
      </CardContent>
    </Card>
  )
}

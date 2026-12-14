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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import {
  act,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { beforeEach, expect, it, vi } from 'vitest'

import { BillingHistoryDialog } from '@/features/wallet/components/dialogs/billing-history-dialog'
import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'

import { CNYWallet } from '../components/cny-wallet'
import { RechargeFormCard } from '../components/recharge-form-card'

const i18n = createInstance()

beforeEach(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'zh',
    fallbackLng: false,
    nsSeparator: false,
    resources: { en, zh },
    interpolation: { escapeValue: false },
  })
})

it('preserves the eight-decimal wallet balance and submits the exact confirmed yuan amount', async () => {
  await i18n.changeLanguage('en')
  const wallet = {
    data: {
      success: true,
      data: {
        currency: 'CNY',
        balance: '90071992.54740993',
        enable_online_topup: true,
        pay_methods: [{ type: 'alipay', name: 'Alipay' }],
        min_topup: '1.00000000',
        topups: { page: 1, page_size: 10, total: 0, items: [] },
      },
    },
  }
  const read = vi
    .spyOn(api, 'get')
    .mockImplementation(async (url) =>
      url === '/api/subscription/cny/plans'
        ? {
            data: {
              success: true,
              data: [
                {
                  id: 1,
                  title: 'CNY plan',
                  price: '1.23000000',
                  budget: '2.00000000',
                  duration_unit: 'month',
                  duration_value: 1,
                  custom_seconds: 0,
                },
              ],
            },
          }
        : wallet
    )
  const create = vi.spyOn(api, 'post').mockResolvedValue({
    data: {
      message: 'success',
      url: 'https://pay.example.test/checkout',
      data: { money: '12.34' },
    },
  })
  const submit = vi
    .spyOn(HTMLFormElement.prototype, 'submit')
    .mockImplementation(() => undefined)
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  try {
    render(
      <I18nextProvider i18n={i18n}>
        <QueryClientProvider client={queryClient}>
          <CNYWallet />
        </QueryClientProvider>
      </I18nextProvider>
    )
    expect(await screen.findByText('¥90071992.54740993')).toBeVisible()
    const amount = screen.getByLabelText('Amount (CNY)')
    fireEvent.change(amount, { target: { value: '12.345' } })
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }))
    await waitFor(() => expect(amount).toHaveAttribute('aria-invalid', 'true'))
    expect(create).not.toHaveBeenCalled()
    fireEvent.change(amount, { target: { value: '12.34' } })
    fireEvent.click(screen.getByRole('button', { name: 'Continue' }))
    const dialog = await screen.findByRole('alertdialog')
    expect(dialog).toHaveTextContent('¥12.34')
    fireEvent.click(within(dialog).getByRole('button', { name: 'Continue' }))
    await waitFor(() => expect(submit).toHaveBeenCalledOnce())
    expect(create).toHaveBeenCalledWith(
      '/api/user/cny/pay',
      { amount: '12.34', payment_method: 'alipay' },
      expect.anything()
    )
    await waitFor(() =>
      expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
    )
    create.mockResolvedValueOnce({ data: { success: true } })
    fireEvent.click(
      await screen.findByRole('button', { name: 'Pay with Balance' })
    )
    const subscription = await screen.findByRole('alertdialog')
    expect(subscription).toHaveTextContent('¥1.23000000')
    fireEvent.click(
      within(subscription).getByRole('button', { name: 'Continue' })
    )
    await waitFor(() =>
      expect(create).toHaveBeenCalledWith('/api/subscription/cny/balance/pay', {
        plan_id: 1,
        order_id: expect.any(String),
      })
    )
  } finally {
    queryClient.clear()
    submit.mockRestore()
    create.mockRestore()
    read.mockRestore()
  }
})

it('translates billing history statuses and updates them when the language changes', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        total: 3,
        items: ['success', 'pending', 'expired'].map((status, id) => ({
          id,
          status,
          amount: 10,
          money: 10,
          trade_no: `order-${id}`,
          payment_method: 'stripe',
          create_time: 1,
        })),
      },
    },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog open onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  await screen.findByText('order-0')
  for (const label of ['成功', '待确认', '已过期']) {
    expect(screen.getByText(label)).toBeVisible()
  }
  await act(() => i18n.changeLanguage('en'))
  for (const label of ['Success', 'Pending', 'Expired']) {
    expect(screen.getByText(label)).toBeVisible()
  }
})

it.each([
  { priceRatio: 7.3, paid: '584', saved: '146', full: '146' },
  { priceRatio: 0.000123, paid: '0.0098', saved: '0.0025', full: '0.0025' },
])(
  'translates recharge presets and minimum amount without changing precision at price ratio $priceRatio',
  async ({ priceRatio, paid, saved, full }) => {
    render(
      <I18nextProvider i18n={i18n}>
        <RechargeFormCard
          topupInfo={{
            enable_online_topup: true,
            enable_stripe_topup: false,
            pay_methods: [],
            min_topup: 1,
            stripe_min_topup: 1,
            amount_options: [100, 20],
            discount: {},
          }}
          presetAmounts={[{ value: 100, discount: 0.8 }, { value: 20 }]}
          selectedPreset={null}
          topupAmount={1}
          paymentAmount={priceRatio}
          priceRatio={priceRatio}
          calculating={false}
          paymentLoading={null}
          redemptionCode=''
          redeeming={false}
          onSelectPreset={vi.fn()}
          onTopupAmountChange={vi.fn()}
          onPaymentMethodSelect={vi.fn()}
          onRedemptionCodeChange={vi.fn()}
          onRedeem={vi.fn()}
        />
      </I18nextProvider>
    )
    expect(screen.getByRole('button', { name: /^100 / })).toHaveTextContent(
      `优惠 20%支付 ${paid} • 节省 ${saved}`
    )
    expect(screen.getByRole('button', { name: /^20 / })).toHaveTextContent(
      `支付 ${full}`
    )
    expect(screen.getByPlaceholderText('最低 1')).toBeVisible()
    await act(() => i18n.changeLanguage('en'))
    expect(screen.getByRole('button', { name: /^100 / })).toHaveTextContent(
      `20% OFFPay ${paid} • Save ${saved}`
    )
    expect(screen.getByRole('button', { name: /^20 / })).toHaveTextContent(
      `Pay ${full}`
    )
    expect(screen.getByPlaceholderText('Minimum 1')).toBeVisible()
  }
)

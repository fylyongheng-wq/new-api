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
import { Plus, Trash2 } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import { SettingsForm } from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'

type CNYPricingTab = 'chat' | 'image' | 'task'

type PriceRow = { id: string; model: string; expression: string }

type CNYPricingValues = Record<CNYPricingTab, string>

const TABS: CNYPricingTab[] = ['chat', 'image', 'task']

const OPTION_KEYS: Record<CNYPricingTab, string> = {
  chat: 'billing_setting.cny_chat_prices',
  image: 'billing_setting.cny_image_prices',
  task: 'billing_setting.cny_task_prices',
}

const TAB_LABELS: Record<CNYPricingTab, string> = {
  chat: 'Chat',
  image: 'Image',
  task: 'Task',
}

let rowSequence = 0

function nextRowId(): string {
  rowSequence += 1
  return `cny-row-${rowSequence}`
}

function parsePriceRows(raw: string): PriceRow[] {
  let parsed: unknown
  try {
    parsed = JSON.parse(raw || '{}')
  } catch {
    return []
  }
  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    return []
  }
  return Object.entries(parsed as Record<string, unknown>).map(
    ([model, expression]) => ({
      id: nextRowId(),
      model,
      expression: typeof expression === 'string' ? expression : '',
    })
  )
}

function serializePriceRows(rows: PriceRow[]): string {
  const result: Record<string, string> = {}
  for (const row of rows) {
    const model = row.model.trim()
    if (!model) {
      continue
    }
    result[model] = row.expression.trim()
  }
  return JSON.stringify(result)
}

function validatePriceRows(rows: PriceRow[]): 'duplicate' | 'empty' | null {
  const seen = new Set<string>()
  for (const row of rows) {
    const model = row.model.trim()
    if (!model) {
      continue
    }
    if (seen.has(model)) {
      return 'duplicate'
    }
    seen.add(model)
    if (!row.expression.trim()) {
      return 'empty'
    }
  }
  return null
}

export function CNYPricingSection(props: { defaultValues: CNYPricingValues }) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const [activeTab, setActiveTab] = useState<CNYPricingTab>('chat')
  const [rows, setRows] = useState<Record<CNYPricingTab, PriceRow[]>>(() => ({
    chat: parsePriceRows(props.defaultValues.chat),
    image: parsePriceRows(props.defaultValues.image),
    task: parsePriceRows(props.defaultValues.task),
  }))

  const dirty = useMemo(
    () =>
      TABS.some(
        (tab) =>
          serializePriceRows(rows[tab]) !==
          serializePriceRows(parsePriceRows(props.defaultValues[tab]))
      ),
    [rows, props.defaultValues]
  )

  function updateRow(
    tab: CNYPricingTab,
    index: number,
    patch: Partial<PriceRow>
  ) {
    setRows((current) => ({
      ...current,
      [tab]: current[tab].map((row, position) =>
        position === index ? { ...row, ...patch } : row
      ),
    }))
  }

  function addRow(tab: CNYPricingTab) {
    setRows((current) => ({
      ...current,
      [tab]: [...current[tab], { id: nextRowId(), model: '', expression: '' }],
    }))
  }

  function removeRow(tab: CNYPricingTab, index: number) {
    setRows((current) => ({
      ...current,
      [tab]: current[tab].filter((_, position) => position !== index),
    }))
  }

  async function onSubmit() {
    const updates: Array<{ key: string; value: string }> = []
    for (const tab of TABS) {
      if (validatePriceRows(rows[tab])) {
        toast.error(
          t('Model names must be unique and expressions cannot be empty')
        )
        return
      }
      const value = serializePriceRows(rows[tab])
      if (value !== serializePriceRows(parsePriceRows(props.defaultValues[tab]))) {
        updates.push({ key: OPTION_KEYS[tab], value })
      }
    }
    if (updates.length === 0) {
      toast.info(t('No changes to save'))
      return
    }
    for (const update of updates) {
      await updateOption.mutateAsync(update)
    }
  }

  return (
    <SettingsSection title={t('CNY Pricing')}>
      <SettingsForm
        onSubmit={(event) => {
          event.preventDefault()
          void onSubmit()
        }}
        autoComplete='off'
      >
        <p className='text-muted-foreground text-sm'>
          {t(
            'Chat and image expressions are priced in RMB per million tokens and per image; task expressions use the plugin usage fields.'
          )}
        </p>
        <Tabs
          value={activeTab}
          onValueChange={(value) => setActiveTab(value as CNYPricingTab)}
        >
          <TabsList>
            {TABS.map((tab) => (
              <TabsTrigger key={tab} value={tab}>
                {t(TAB_LABELS[tab])}
              </TabsTrigger>
            ))}
          </TabsList>
          {TABS.map((tab) => (
            <TabsContent key={tab} value={tab} className='flex flex-col gap-3'>
              {rows[tab].length === 0 ? (
                <p className='text-muted-foreground text-sm'>
                  {t('No models configured')}
                </p>
              ) : null}
              {rows[tab].map((row, index) => (
                <div
                  key={row.id}
                  className='grid items-end gap-3 sm:grid-cols-[minmax(0,1fr)_minmax(0,2fr)_auto]'
                >
                  <div className='flex flex-col gap-1.5'>
                    <Label htmlFor={`cny-model-${tab}-${index}`}>
                      {t('Model Name')}
                    </Label>
                    <Input
                      id={`cny-model-${tab}-${index}`}
                      value={row.model}
                      onChange={(event) =>
                        updateRow(tab, index, { model: event.target.value })
                      }
                      autoComplete='off'
                    />
                  </div>
                  <div className='flex flex-col gap-1.5'>
                    <Label htmlFor={`cny-expression-${tab}-${index}`}>
                      {t('Price Expression')}
                    </Label>
                    <Input
                      id={`cny-expression-${tab}-${index}`}
                      value={row.expression}
                      onChange={(event) =>
                        updateRow(tab, index, {
                          expression: event.target.value,
                        })
                      }
                      autoComplete='off'
                    />
                  </div>
                  <Button
                    type='button'
                    size='icon'
                    variant='ghost'
                    aria-label={t('Remove')}
                    onClick={() => removeRow(tab, index)}
                  >
                    <Trash2 />
                  </Button>
                </div>
              ))}
              <div>
                <Button
                  type='button'
                  size='sm'
                  variant='outline'
                  onClick={() => addRow(tab)}
                >
                  <Plus data-icon='inline-start' />
                  <span>{t('Add Model')}</span>
                </Button>
              </div>
            </TabsContent>
          ))}
        </Tabs>
        <SettingsPageFormActions
          onSave={() => void onSubmit()}
          isSaving={updateOption.isPending}
          isSaveDisabled={!dirty}
        />
      </SettingsForm>
    </SettingsSection>
  )
}

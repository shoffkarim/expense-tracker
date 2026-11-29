import { useState } from 'react';
import { Button, Checkbox, TextInput } from '@mantine/core';
import { CalendarInput, Choice } from './Controls';
import { api, type GoalConfig, type GoalView } from './api';
import { cleanMoneyInput, moneyInput, parseMoneyInput, today, useMoney, dateLabel, message } from './ui';

export type GoalDraft = { target: string; deadline: string; mode: 'monthly' | 'daily' | 'weekly'; weekday: number; amount: string; days: Record<string,string> };
export function goalDraft(config?: GoalConfig): GoalDraft {
  return { target: config ? moneyInput(config.targetMinor) : '', deadline: config?.deadline || '', mode: config?.schedule.mode || 'monthly', weekday: config?.schedule.weekday ?? 1, amount: config ? moneyInput(config.schedule.amountMinor) : '', days: Object.fromEntries(Object.entries(config?.schedule.days || {}).map(([day,amount])=>[day,moneyInput(amount)])) };
}
export function goalConfig(draft: GoalDraft): GoalConfig {
  const positive = (value: string) => { const amount = parseMoneyInput(value); if (amount <= 0) throw new Error('Суммы цели и взносов должны быть больше нуля.'); return amount; };
  if (!draft.deadline) throw new Error('Укажите дату цели.');
  if (draft.mode === 'monthly' && !Object.keys(draft.days).length) throw new Error('Выберите хотя бы один день месяца.');
  return { targetMinor: positive(draft.target), deadline: draft.deadline, schedule: { mode: draft.mode, weekday: draft.weekday, amountMinor: draft.mode === 'monthly' ? 0 : positive(draft.amount), days: draft.mode === 'monthly' ? Object.fromEntries(Object.entries(draft.days).map(([day,amount])=>[day,positive(amount)])) : {} } };
}
export function GoalFields({draft,onChange,initial,editing=false}:{draft:GoalDraft;onChange:(v:GoalDraft)=>void;initial:string;editing?:boolean}) {
  const money=useMoney();const [preview,setPreview]=useState<GoalView|null>(null);const [error,setError]=useState('');const [busy,setBusy]=useState(false);
  const change=(value:Partial<GoalDraft>)=>{setPreview(null);setError('');onChange({...draft,...value});};
  async function calculate(){setBusy(true);setError('');try{setPreview(await api<GoalView>('/goals/preview','POST',{...goalConfig(draft),initialMinor:parseMoneyInput(initial,true)}));}catch(e){setError(message(e));}finally{setBusy(false);}}
  return <div className="goal-fields">
    <TextInput label="Сумма цели, ₽" required value={draft.target} onChange={e=>change({target:cleanMoneyInput(e.target)})}/>
    <CalendarInput label="Желаемая дата достижения" required min={editing?'1900-01-01':today()} value={draft.deadline} onChange={e=>change({deadline:e.target.value})}/>
    <Choice label="Расписание взносов" value={draft.mode} onChange={e=>change({mode:e.target.value as GoalDraft['mode']})}><option value="monthly">В выбранные дни месяца</option><option value="daily">Ежедневно</option><option value="weekly">Еженедельно</option></Choice>
    {draft.mode==='monthly' ? <><p>Выберите дни и сумму для каждого. Несуществующие дни месяца пропускаются.</p><div className="goal-days">{Array.from({length:31},(_,i)=>String(i+1)).map(day=><Checkbox key={day} label={day} checked={day in draft.days} onChange={e=>{const days={...draft.days};if(e.currentTarget.checked)days[day]='';else delete days[day];change({days});}}/>)}</div><div className="goal-amounts">{Object.keys(draft.days).map(day=><TextInput key={day} label={`${day}-го числа, ₽`} required inputMode="decimal" value={draft.days[day]} onChange={e=>change({days:{...draft.days,[day]:cleanMoneyInput(e.target)}})}/>)}</div></> : <>
      {draft.mode==='weekly'&&<Choice label="День недели" value={draft.weekday} onChange={e=>change({weekday:Number(e.target.value)})}>{['Воскресенье','Понедельник','Вторник','Среда','Четверг','Пятница','Суббота'].map((day,i)=><option key={day} value={i}>{day}</option>)}</Choice>}
      <TextInput label="Каждый взнос, ₽" required inputMode="decimal" value={draft.amount} onChange={e=>change({amount:cleanMoneyInput(e.target)})}/>
    </>}
    {editing?<p className="field-note">Новое расписание действует с завтрашнего дня. Выполненные взносы сохраняются. Разовые изменения для удалённых дат будут отменены.</p>:<><Button type="button" variant="light" loading={busy} onClick={()=>void calculate()}>Рассчитать план</Button>{preview&&<p role="status">{preview.achieved?'Цель уже достигнута.':preview.forecastDate?`Прогноз достижения: ${dateLabel(preview.forecastDate)}.`:'Цель не достигается за 100 лет.'} К желаемому сроку: {money(preview.deadlineBalanceMinor)}.</p>}</>}
    {error&&<p role="alert">{error}</p>}
  </div>;
}

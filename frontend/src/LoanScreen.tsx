import { useEffect, useState, type FormEvent } from 'react';
import { Badge, Button, TextInput, Title } from '@mantine/core';
import { api, type LoanInstallment, type LoanTerms, type LoanView, type Screen } from './api';
import { CalendarInput } from './Controls';
import { OperationForm } from './Forms';
import { BalanceChart } from './GoalScreen';
import { ErrorNotice, Modal, cleanMoneyInput, dateLabel, message, parseMoneyInput, today, useMoney } from './ui';

type LoanDraft = {
  name: string;
  initial: string;
  startDate: string;
  firstPaymentDate: string;
  monthly: string;
  annualRate: string;
  deadline: string;
};

type LoanFormProps = { onClose: () => void; onSaved: (notice: string) => void };

export function LoanForm({ onClose, onSaved }: LoanFormProps) {
  const [draft, setDraft] = useState<LoanDraft>(() => ({
    name: '', initial: '', startDate: today(), firstPaymentDate: '', monthly: '', annualRate: '', deadline: '',
  }));
  const [preview, setPreview] = useState<LoanView | null>(null);
  const [action, setAction] = useState<'preview' | 'save' | null>(null);
  const [error, setError] = useState('');
  function change(field: keyof LoanDraft, value: string) {
    setDraft(previous => ({ ...previous, [field]: value }));
    setPreview(null);
  }
  function terms(): LoanTerms {
    if (!/^\d+(?:[.,]\d{1,2})?$/.test(draft.annualRate)) {
      throw new Error('Укажите годовую ставку с точностью до сотых.');
    }
    return {
      initialMinor: parseMoneyInput(draft.initial),
      startDate: draft.startDate,
      firstPaymentDate: draft.firstPaymentDate,
      monthlyMinor: parseMoneyInput(draft.monthly),
      annualRateBps: parseMoneyInput(draft.annualRate),
      deadline: draft.deadline,
    };
  }
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (action) return;
    const submitter = (event.nativeEvent as SubmitEvent).submitter as HTMLButtonElement | null;
    const nextAction = submitter?.value === 'preview' ? 'preview' : 'save';
    setAction(nextAction);
    setError('');
    try {
      const input = terms();
      if (nextAction === 'preview') {
        setPreview(await api<LoanView>('/loans/preview', 'POST', input));
      } else {
        await api('/loans', 'POST', { ...input, name: draft.name, color: '#9a6046', icon: 'bank' });
        onSaved('Кредит создан.');
        onClose();
      }
    } catch (error) {
      setError(message(error));
    } finally {
      setAction(null);
    }
  }
  return <Modal title="Новый кредит" busy={action !== null} onClose={onClose}>
    <form onSubmit={submit}>
      <fieldset disabled={action !== null}>
        <TextInput label="Название" className="field" required data-autofocus maxLength={80} value={draft.name} onChange={event => change('name', event.target.value)} />
        <TextInput label="Сумма кредита или остаток, ₽" className="field" required inputMode="decimal" value={draft.initial} onChange={event => change('initial', cleanMoneyInput(event.target))} />
        <CalendarInput label="Дата начального остатка" className="field" required max={today()} value={draft.startDate} onChange={event => change('startDate', event.target.value)} />
        <CalendarInput label="Дата первого платежа" className="field" required value={draft.firstPaymentDate} onChange={event => change('firstPaymentDate', event.target.value)} />
        <TextInput label="Ежемесячный платёж, ₽" className="field" required inputMode="decimal" value={draft.monthly} onChange={event => change('monthly', cleanMoneyInput(event.target))} />
        <TextInput label="Годовая ставка, %" className="field" required inputMode="decimal" value={draft.annualRate} onChange={event => change('annualRate', event.target.value)} />
        <CalendarInput label="Желаемая дата погашения" className="field" required value={draft.deadline} onChange={event => change('deadline', event.target.value)} />
      </fieldset>
      <ErrorNotice error={error} />
      <div className="goal-actions">
        <Button type="submit" value="preview" variant="light" loading={action === 'preview'} disabled={action === 'save'}>Рассчитать план</Button>
        <Button type="submit" loading={action === 'save'} disabled={action === 'preview'}>Создать кредит</Button>
      </div>
    </form>
    {preview && <LoanPlan key={JSON.stringify(preview.terms)} data={preview} />}
  </Modal>;
}

const installmentLabels: Record<LoanInstallment['status'], string> = {
  paid: 'Оплачено', overdue: 'Просрочено', partial: 'Оплачено частично',
  pending: 'Запланировано', settled: 'Закрыто при погашении',
};

function LoanPlan({ data }: { data: LoanView }) {
  const money = useMoney();
  const [rowLimit, setRowLimit] = useState(12);
  const forecast = data.paidOff ? 'Кредит погашен' : data.forecastDate
    ? `Прогноз погашения · ${dateLabel(data.forecastDate)}`
    : 'При текущем платеже долг не погашается в пределах 100 лет расчёта';
  return <>
    <div className="goal-summary">
      <p>Желаемая дата · <strong>{dateLabel(data.terms.deadline)}</strong></p>
      <p>Остаток с процентами на эту дату · <strong>{money(data.deadlineDebtMinor)}</strong></p>
      <p>{forecast}</p>
    </div>
    <BalanceChart data={data} deadline={data.terms.deadline} />
    <Title order={2}>Платежи</Title>
    {data.installments.length === 0 && <p>Запланированных платежей нет.</p>}
    <div className="goal-installments">
      {data.installments.slice(0, rowLimit).map(row => <article key={row.date} className={`goal-installment goal-${row.status}`}>
        <div>
          <strong>{dateLabel(row.date)}</strong>
          <p>{money(row.paidMinor)} / {money(row.amountMinor)}</p>
          <p>Основной долг · {money(row.principalMinor)}. Проценты · {money(row.interestMinor)}.</p>
        </div>
        <Badge color={row.status === 'overdue' ? 'red' : row.status === 'paid' || row.status === 'settled' ? 'gray' : 'blue'}>{installmentLabels[row.status]}</Badge>
      </article>)}
    </div>
    {rowLimit < data.installments.length && <Button variant="light" onClick={() => setRowLimit(limit => limit + 12)}>Показать ещё</Button>}
  </>;
}

export function LoanScreen({ id, screen, revision, onChanged }: { id: number; screen: Screen; revision: number; onChanged: LoanFormProps['onSaved'] }) {
  const money = useMoney();
  const [data, setData] = useState<LoanView | null>(null);
  const [error, setError] = useState('');
  const [retry, setRetry] = useState(0);
  const [paying, setPaying] = useState(false);
  const category = screen.categories.find(category => category.id === id && category.loanPrincipalMinor !== undefined);
  useEffect(() => {
    const controller = new AbortController();
    setError('');
    api<LoanView>(`/loans/${id}`, 'GET', undefined, controller.signal)
      .then(view => { if (!controller.signal.aborted) setData(view); })
      .catch(error => { if (!controller.signal.aborted) setError(message(error)); });
    return () => controller.abort();
  }, [id, revision, retry]);
  return <section>
    <a href="#/dashboard">← К обзору</a>
    {category && <div className="section-heading"><Title order={1}>{category.name}</Title></div>}
    <ErrorNotice error={error} />
    {error && <Button variant="subtle" onClick={() => setRetry(value => value + 1)}>Повторить загрузку</Button>}
    {!data && !error && <p role="status">Загружаем кредит…</p>}
    {data && category && <>
      <Title order={2}>Основной долг · {money(data.principalMinor)}</Title>
      <div className="goal-summary">
        <p>К погашению сегодня · <strong>{money(data.payoffMinor)}</strong></p>
        <p>Начисленные проценты · {money(data.interestMinor)}</p>
        <p>Ежемесячный платёж · {money(data.terms.monthlyMinor)}</p>
        <p>Годовая ставка · {(data.terms.annualRateBps / 100).toLocaleString('ru-RU')}%</p>
      </div>
      <div className="goal-actions">
        <Button disabled={category.archived || data.paidOff || !screen.accounts.some(account => !account.archived)} onClick={() => setPaying(true)}>Внести платёж</Button>
        <a href={`#/history?categoryId=${id}`}>Все операции</a>
      </div>
      {data.overpayments.length > 0 && <details>
        <summary>Переплаты ({data.overpayments.length})</summary>
        {data.overpayments.map((point, index) => <p key={index}>{dateLabel(point.date)} · {money(point.amountMinor)}</p>)}
      </details>}
      <LoanPlan data={data} />
    </>}
    {paying && <OperationForm screen={screen} initial={{ kind: 'expense', categoryId: id }} onClose={() => setPaying(false)} onSaved={onChanged} />}
  </section>;
}

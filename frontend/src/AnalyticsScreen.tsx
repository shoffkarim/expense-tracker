import { Button, Tabs, Title } from '@mantine/core';
import { useEffect, useState } from 'react';
import { CategoryDonut } from './CategoryDonut';
import { DynamicsCharts, LimitCharts, type ChartData } from './AnalyticsCharts';
import { api, type Screen } from './api';
import { OperationFilters, type OperationFilter } from './OperationFilters';
import { ErrorNotice, message, today } from './ui';

type Analytics = { totalMinor: number; categories: { categoryId: number; name: string; color: string; amountMinor: number }[] };
type RequestState = { url: string; revision: number } & ({ data: Analytics | ChartData } | { error: string });

function monthDates(month: string) {
  const [year, number] = month.split('-').map(Number);
  return { from: month + '-01', to: month + '-' + new Date(year, number, 0).getDate() };
}

export function AnalyticsScreen({ screen, revision }: { screen: Screen; revision: number }) {
  const [month, setMonth] = useState(() => today().slice(0, 7));
  const [sliding, setSliding] = useState(true);
  const [tab, setTab] = useState<string | null>('structure');
  const [kind, setKind] = useState<'expense' | 'income'>('expense');
  const [filter, setFilter] = useState<OperationFilter>(() => ({ accountId: '', categoryId: '', tag: '', ...monthDates(month) }));
  const [result, setResult] = useState<RequestState | null>(null);
  const [retry, setRetry] = useState(0);

  const query = new URLSearchParams({ accountId: filter.accountId, from: filter.from, to: filter.to });
  if (tab === 'structure') query.set('kind', kind);
  const url = (tab === 'structure' ? '/analytics?' : '/analytics/charts?') + query.toString();

  useEffect(() => {
    const controller = new AbortController();
    api<Analytics | ChartData>(url, 'GET', undefined, controller.signal)
      .then(data => { if (!controller.signal.aborted) setResult({ url, revision, data }); })
      .catch(error => { if (!controller.signal.aborted) setResult({ url, revision, error: message(error) }); });
    return () => controller.abort();
  }, [url, revision, retry]);

  function move(delta: number) {
    const [year, number] = month.split('-').map(Number);
    const date = new Date(year, number - 1 + delta, 1);
    const next = String(date.getFullYear()) + '-' + String(date.getMonth() + 1).padStart(2, '0');
    setMonth(next);
    setFilter(current => ({ ...current, ...monthDates(next) }));
  }

  const allTime = !filter.from && !filter.to;
  const current = result?.url === url && result.revision === revision ? result : null;
  const data = current && 'data' in current ? current.data : null;
  const error = current && 'error' in current ? current.error : '';
  const status = <>
    <ErrorNotice error={error} />
    {error && <Button onClick={() => { setResult(null); setRetry(value => value + 1); }}>Повторить загрузку</Button>}
    {!current && <p role="status">Загружаем аналитику…</p>}
  </>;

  return <section className="dashboard-section">
    <Title order={1}>Аналитика</Title>
    <OperationFilters filter={filter} updateFilter={(key, value) => {
      setSliding(false);
      setFilter(current => ({ ...current, [key]: value }));
    }} screen={screen} tags={[]} analytics />
    <div className="analytics-toolbar">
      <Button variant="subtle" onClick={() => {
        setSliding(allTime);
        setFilter(current => ({ ...current, ...(allTime ? monthDates(month) : { from: '', to: '' }) }));
      }}>{allTime ? 'По месяцам' : 'За все время'}</Button>
      <Button variant="subtle" onClick={() => {
        const next = today().slice(0, 7);
        setMonth(next);
        setSliding(true);
        setFilter({ accountId: '', categoryId: '', tag: '', ...monthDates(next) });
      }}>Сбросить фильтры</Button>
    </div>
    <div className="analytics-toolbar">
      {sliding && <Button aria-label="Предыдущий месяц" disabled={month === '1900-01'} onClick={() => move(-1)}>←</Button>}
      <Title order={2}>{sliding ? new Intl.DateTimeFormat('ru-RU', { month: 'long', year: 'numeric' }).format(new Date(month + '-01T12:00:00')) : allTime ? 'За все время' : 'Выбранный период'}</Title>
      {sliding && <Button aria-label="Следующий месяц" disabled={month === '9999-12'} onClick={() => move(1)}>→</Button>}
    </div>
    <Tabs value={tab} onChange={setTab} keepMounted={false}>
      <Tabs.List>
        <Tabs.Tab value="structure">Структура</Tabs.Tab>
        <Tabs.Tab value="dynamics">Динамика</Tabs.Tab>
        <Tabs.Tab value="limit">Лимит</Tabs.Tab>
      </Tabs.List>
      <Tabs.Panel value="structure" pt="md">
        <div className="analytics-kind">
          {(['expense', 'income'] as const).map(value => <Button key={value} variant={kind === value ? 'filled' : 'light'}
            aria-pressed={kind === value} onClick={() => setKind(value)}>{value === 'expense' ? 'Расходы' : 'Доходы'}</Button>)}
        </div>
        {tab === 'structure' && status}
        {data && 'categories' in data && <CategoryDonut categories={screen.categories.filter(category => category.kind === kind)} data={data} />}
      </Tabs.Panel>
      <Tabs.Panel value="dynamics" pt="md">
        {tab === 'dynamics' && status}
        {data && 'expenses' in data && tab === 'dynamics' && <DynamicsCharts data={data} accountId={filter.accountId} />}
      </Tabs.Panel>
      <Tabs.Panel value="limit" pt="md">
        {tab === 'limit' && status}
        {data && 'expenses' in data && tab === 'limit' && <LimitCharts data={data} limit={screen.monthlyLimitMinor ?? null} />}
      </Tabs.Panel>
    </Tabs>
  </section>;
}

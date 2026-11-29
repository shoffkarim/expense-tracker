import { Paper, Text, Title, Tooltip } from '@mantine/core';
import type { ReactNode } from 'react';
import { dateLabel, useMoney } from './ui';

type Period = { from: string; to: string };
type Amount = { amountMinor: number };

export type ChartData = {
  granularity: 'day' | 'week' | 'month' | 'year';
  expenses: (Period & Amount)[];
  monthly: (Period & { incomeMinor: number; expenseMinor: number })[];
  cumulative: (Amount & { date: string })[];
  comparison: {
    current: Period;
    previous: Period | null;
    categories: { categoryId: number; name: string; archived: boolean; currentMinor: number; previousMinor: number }[];
  };
};

const monthFormat = new Intl.DateTimeFormat('ru-RU', { month: 'short', year: 'numeric', timeZone: 'UTC' });
const monthLabel = (date: string) => monthFormat.format(new Date(date)).replace(/\s*г\.$/, '');
const shortDay = (date: string) => date.slice(5).split('-').reverse().join('.');
const periodLabel = ({ from, to }: Period) => from === to ? dateLabel(from) : dateLabel(from) + ' — ' + dateLabel(to);
const gridStops = [0, 0.5, 1];

function ChartCard({ title, description, children }: { title: string; description?: string; children: ReactNode }) {
  return <Paper component="section" withBorder p="md" radius="md" className="analytics-card">
    <Title order={3}>{title}</Title>
    {description && <Text size="sm" c="dimmed">{description}</Text>}
    {children}
  </Paper>;
}

function Axis({ max }: { max: number }) {
  const money = useMoney();
  return <div className="analytics-axis" aria-hidden="true">
    {gridStops.map(stop => <span key={stop} style={{ top: 100 * stop + '%' }}>{money(Math.round(max * (1 - stop)))}</span>)}
  </div>;
}

function Grid() {
  return <div className="analytics-grid" aria-hidden="true">
    {gridStops.map(stop => <span key={stop} style={{ top: 100 * stop + '%' }} />)}
  </div>;
}

type Tone = 'expense' | 'income' | 'current' | 'previous' | 'limit';

function Legend({ entries }: { entries: { label: string; tone: Tone }[] }) {
  return <ul className="analytics-legend">
    {entries.map(({ label, tone }) => <li key={tone}><span className={'analytics-swatch ' + tone} aria-hidden="true" />{label}</li>)}
  </ul>;
}

type Column = { from: string; label: string; detail: string; href?: string; bars: { amount: number; tone: Tone }[] };

function ColumnChart({ columns }: { columns: Column[] }) {
  if (!columns.some(column => column.bars.some(bar => bar.amount > 0))) {
    return <Text size="sm" c="dimmed">За этот период операций нет.</Text>;
  }
  const max = columns.reduce((largest, { bars }) => Math.max(largest, ...bars.map(bar => bar.amount)), 1);
  return <div className="analytics-cartesian">
    <Axis max={max} />
    <div className="analytics-scroll">
      <div className="analytics-columns">
        <Grid />
        {columns.map(({ from, label, detail, href, bars }) => {
          const content = <>
            <svg aria-hidden="true" viewBox="0 0 48 100" preserveAspectRatio="none">
              {bars.map(({ amount, tone }, index) => {
                const width = (28 - 2 * (bars.length - 1)) / bars.length;
                const height = amount / max * 100;
                return <rect key={tone} className={tone} x={10 + index * (width + 2)} y={100 - height} width={width} height={height} />;
              })}
            </svg>
            <span aria-hidden="true">{label}</span>
          </>;
          return <Tooltip key={from} label={detail} multiline maw={280} events={{ hover: true, focus: true, touch: false }}>
            {href
              ? <a className="analytics-column" aria-label={detail} href={href}>{content}</a>
              : <div className="analytics-column" tabIndex={0} role="img" aria-label={detail}>{content}</div>}
          </Tooltip>;
        })}
      </div>
    </div>
  </div>;
}

export function DynamicsCharts({ data, accountId }: { data: ChartData; accountId: string }) {
  const money = useMoney();
  const labels = {
    day: shortDay,
    week: shortDay,
    month: monthLabel,
    year: (date: string) => date.slice(0, 4),
  };
  const granularities = { day: 'по дням', week: 'по неделям', month: 'по месяцам', year: 'по годам' };
  const expenses = data.expenses.map(bucket => {
    const query = new URLSearchParams({ kind: 'expense', from: bucket.from, to: bucket.to });
    if (accountId) query.set('accountId', accountId);
    return {
      from: bucket.from,
      label: labels[data.granularity](bucket.from),
      detail: periodLabel(bucket) + ' · Расходы ' + money(bucket.amountMinor),
      href: '#/history?' + query.toString(),
      bars: [{ amount: bucket.amountMinor, tone: 'expense' as const }],
    };
  });
  const flows = data.monthly.map(flow => ({
    from: flow.from,
    label: monthLabel(flow.from),
    detail: periodLabel(flow) + ' · Доходы ' + money(flow.incomeMinor) + ' · Расходы ' + money(flow.expenseMinor) + ' · Разница ' + money(flow.incomeMinor - flow.expenseMinor),
    bars: [{ amount: flow.incomeMinor, tone: 'income' as const }, { amount: flow.expenseMinor, tone: 'expense' as const }],
  }));
  const first = data.monthly[0];
  const last = data.monthly.at(-1);
  return <div className="analytics-cards">
    <ChartCard title={'Расходы ' + granularities[data.granularity]}
      description={data.expenses.length ? periodLabel({ from: data.expenses[0].from, to: data.expenses[data.expenses.length - 1].to }) : undefined}>
      <ColumnChart columns={expenses} />
    </ChartCard>
    <ChartCard title="Доходы и расходы по месяцам" description={first && last ? periodLabel({ from: first.from, to: last.to }) : undefined}>
      <Legend entries={[{ label: 'Доходы', tone: 'income' }, { label: 'Расходы', tone: 'expense' }]} />
      <ColumnChart columns={flows} />
    </ChartCard>
  </div>;
}

function CumulativeChart({ points, limit }: { points: ChartData['cumulative']; limit: number | null }) {
  const money = useMoney();
  const last = points.at(-1);
  if (!last) return null;
  const max = Math.max(last.amountMinor, limit ?? 0, 1);
  const y = (amount: number) => 100 - amount / max * 100;
  const x = (index: number) => (index + 0.5) / points.length * 100;
  const steps = points.slice(1).map((point, index) => 'H ' + x(index + 1) + ' V ' + y(point.amountMinor)).join(' ');
  const path = 'M 0 ' + y(points[0].amountMinor) + ' ' + steps + ' H 100';
  const labels = [...new Set([0, Math.floor(points.length / 2), points.length - 1])];
  return <>
    <Legend entries={[
      { label: 'Накопленные расходы', tone: 'expense' },
      ...(limit == null ? [] : [{ label: 'Общий лимит · ' + money(limit), tone: 'limit' as const }]),
    ]} />
    {limit == null && <Text size="sm" c="dimmed">Общий месячный лимит не задан.</Text>}
    {last.amountMinor === 0 && <Text size="sm" c="dimmed">За этот период расходов нет.</Text>}
    <div className="analytics-cartesian">
      <Axis max={max} />
      <div>
        <div className="analytics-line-plot">
          <Grid />
          <svg aria-hidden="true" viewBox="0 0 100 100" preserveAspectRatio="none">
            {limit != null && <line className="limit" x1="0" x2="100" y1={y(limit)} y2={y(limit)} vectorEffect="non-scaling-stroke" />}
            <path className="expense" d={path} vectorEffect="non-scaling-stroke" />
          </svg>
          {points.map(({ date, amountMinor }, index) => {
            const detail = dateLabel(date) + ' · ' + money(amountMinor);
            return <Tooltip key={date} label={detail} events={{ hover: true, focus: true, touch: false }}>
              <span className="analytics-point" style={{ left: x(index) + '%', top: y(amountMinor) + '%' }}
                role="img" tabIndex={0} aria-label={detail} />
            </Tooltip>;
          })}
        </div>
        <div className="analytics-line-labels" aria-hidden="true">
          {labels.map(index => <span key={index} style={{ left: x(index) + '%' }}>{shortDay(points[index].date)}</span>)}
        </div>
      </div>
    </div>
  </>;
}

function CategoryComparison({ comparison }: { comparison: ChartData['comparison'] }) {
  const money = useMoney();
  const { categories, current, previous } = comparison;
  if (!previous) return <Text size="sm" c="dimmed">Предыдущий месяц вне доступного периода.</Text>;
  const max = categories.reduce((largest, row) => Math.max(largest, row.currentMinor, row.previousMinor), 1);
  return <>
    <Legend entries={[{ label: periodLabel(current), tone: 'current' }, { label: periodLabel(previous), tone: 'previous' }]} />
    {categories.length === 0 ? <Text size="sm" c="dimmed">За эти периоды расходов нет.</Text> : <ul className="analytics-comparison">
      {categories.map(row => <li key={row.categoryId}>
        <Text size="sm" fw={600}>{row.name}{row.archived && ' · архив'}</Text>
        {([{ tone: 'current', amount: row.currentMinor, dates: current }, { tone: 'previous', amount: row.previousMinor, dates: previous }] as const)
          .map(({ tone, amount, dates }) => <div key={tone} className="analytics-comparison-bar">
            <svg aria-hidden="true" viewBox="0 0 100 10" preserveAspectRatio="none">
              <rect className={tone} width={amount / max * 100} height="10" />
            </svg>
            <Text size="sm" aria-label={periodLabel(dates) + ' · ' + money(amount)}>{money(amount)}</Text>
          </div>)}
      </li>)}
    </ul>}
  </>;
}

export function LimitCharts({ data, limit }: { data: ChartData; limit: number | null }) {
  return <div className="analytics-cards">
    <ChartCard title="Накопленные расходы и лимит" description={periodLabel(data.comparison.current) + ' · Все счета'}>
      <CumulativeChart points={data.cumulative} limit={limit} />
    </ChartCard>
    <ChartCard title="Сравнение расходов по категориям">
      <CategoryComparison comparison={data.comparison} />
    </ChartCard>
  </div>;
}

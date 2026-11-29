import { useEffect, useState } from 'react';
import { Badge, Button, Progress, TextInput, Title, Tooltip } from '@mantine/core';
import { api, type Account, type GoalInstallment, type GoalInstallments, type GoalView, type GoalPoint, type Operation, type OperationInput, type Screen } from './api';
import { AccountForm, OperationForm } from './Forms';
import { ErrorNotice, Modal, cleanMoneyInput, dateLabel, message, moneyInput, parseMoneyInput, useMoney } from './ui';

export function GoalChart({data}:{data:GoalView}) {
 return <BalanceChart data={data} deadline={data.config.deadline} targetMinor={data.config.targetMinor}/>;
}

type BalanceSeries = {actual: GoalPoint[]; forecast: GoalPoint[]; baseline: GoalPoint[]};
export function BalanceChart({data, deadline, targetMinor}: {data: BalanceSeries; deadline: string; targetMinor?: number}) {
 const isLoan = targetMinor === undefined;
 const money=useMoney(); const [active,setActive]=useState('');
 const lines=[{name:'Факт',color:'#237d56',points:data.actual,dash:''},{name:'Прогноз',color:'#426bc4',points:data.forecast,dash:'7 5'},{name:'План без пропусков',color:'#969696',points:data.baseline,dash:'2 5'}];
 const all=lines.flatMap(line=>line.points);
 const stamp=(date:string)=>Date.parse(`${date}T00:00:00Z`);
 const dates=all.map(p=>stamp(p.date));dates.push(stamp(deadline));
 const first=dates.reduce((a,b)=>Math.min(a,b),Infinity),last=dates.reduce((a,b)=>Math.max(a,b),first+86400000);
 const values=all.map(p=>p.balanceMinor);const low=values.reduce((a,b)=>Math.min(a,b),0),high=values.reduce((a,b)=>Math.max(a,b),Math.max(targetMinor ?? 0,low+1));
 const x=(date:string)=>65+(stamp(date)-first)/(last-first)*790;
 const y=(amount:number)=>250-(amount-low)/(high-low)*220;
 function linePath(points: GoalPoint[]) {
  return points.map((point, index) => {
   const position = `${x(point.date)},${y(point.balanceMinor)}`;
   return isLoan && index > 0 ? `${x(point.date)},${y(points[index - 1].balanceMinor)} ${position}` : position;
  }).join(' ');
 }
 return <section className="goal-chart" aria-label={isLoan ? 'График погашения' : 'График накопления'}>
 <div className="goal-legend">{lines.map(line=><span key={line.name} style={{color:line.color}}>{line.dash?'┄':'━'} {line.name}</span>)}</div>
 <div className="goal-chart-plot"><svg viewBox="0 0 900 300" role="img" aria-label={isLoan ? 'Остаток основного долга по датам' : 'Сумма накопления по датам'}>
 {[0,0.5,1].map(f=>{const amount=low+(high-low)*f;return <g key={f}><line x1="65" x2="855" y1={y(amount)} y2={y(amount)} stroke="#ddd"/><text x="60" y={y(amount)-5} fontSize="11" fill="currentColor">{money(Math.round(amount))}</text></g>;})}
 <line x1={x(deadline)} x2={x(deadline)} y1="25" y2="250" stroke="#c7853d" strokeDasharray="4 4"/><text x={Math.min(x(deadline),755)} y="15" fontSize="11" fill="currentColor">Желаемая дата</text>
 {targetMinor !== undefined && <line x1="65" x2="855" y1={y(targetMinor)} y2={y(targetMinor)} stroke="#c7853d" strokeDasharray="4 4"/>}
 {lines.slice().reverse().map(line=><g key={line.name}><polyline points={linePath(line.points)} fill="none" stroke={line.color} strokeWidth={line.name==='План без пропусков'?1:2} strokeDasharray={line.dash}/>{line.name!=='План без пропусков'&&line.points.filter(p=>p.amountMinor!==0).map((p,i)=>{
 const label=`${line.name}: ${dateLabel(p.date)}, ${money(p.amountMinor)}; ${isLoan ? 'остаток тела' : 'накоплено'} ${money(p.balanceMinor)}`;
 return <Tooltip key={`${p.date}-${i}`} label={label} withinPortal><circle cx={x(p.date)} cy={y(p.balanceMinor)} r="3.5" fill={line.color} tabIndex={0} role="img" aria-label={label} onFocus={()=>setActive(label)} onClick={()=>setActive(label)}><title>{label}</title></circle></Tooltip>;
 })}</g>)}
 <text x="65" y="280" fontSize="12" fill="currentColor">{dateLabel(new Date(first).toISOString().slice(0,10))}</text><text x="855" y="280" textAnchor="end" fontSize="12" fill="currentColor">{dateLabel(new Date(last).toISOString().slice(0,10))}</text>
 </svg></div><p className="field-note" aria-live="polite">{active||'Нажмите на точку, чтобы увидеть дату и сумму платежа.'}</p>
 </section>;
}

export function GoalScreen({id,screen,revision,onChanged}:{id:number;screen:Screen;revision:number;onChanged:(notice:string)=>void}) {
 const money=useMoney();const account=screen.accounts.find(a=>a.id===id);
 const [data,setData]=useState<GoalView|null>(null);const [rows,setRows]=useState<GoalInstallment[]>([]);const [total,setTotal]=useState(0);const [page,setPage]=useState(1);const [retry,setRetry]=useState(0);const [error,setError]=useState('');const [busy,setBusy]=useState(false);
 const [operation,setOperation]=useState<Operation|null>(null);
 const [editing,setEditing]=useState(false);const [transfer,setTransfer]=useState<Partial<OperationInput>|null>(null);const [installment,setInstallment]=useState<GoalInstallment|null>(null);
 useEffect(()=>{setPage(1);setRows([]);},[id,revision]);
 useEffect(()=>{const controller=new AbortController();setBusy(true);setError('');
 Promise.all([api<GoalView>(`/goals/${id}`,'GET',undefined,controller.signal),api<GoalInstallments>(`/goals/${id}/installments?page=${page}`,'GET',undefined,controller.signal)]).then(([view,result])=>{if(controller.signal.aborted)return;setData(view);setTotal(result.total);setRows(old=>page===1?result.installments:[...old,...result.installments.filter(row=>!old.some(previous=>previous.date===row.date))]);}).catch(e=>{if(!controller.signal.aborted)setError(message(e));}).finally(()=>{if(!controller.signal.aborted)setBusy(false);});return()=>controller.abort();},[id,revision,page,retry]);
 if(!account||account.type!=='goal')return <p>Цель не найдена. <a href="#/dashboard">К счетам</a></p>;
 const deposit=(amount?:number)=>setTransfer({kind:'transfer',destinationAccountId:id,amountMinor:amount});
 return <section>
 <a href="#/dashboard">← К счетам</a><div className="section-heading"><Title order={1}>{account.name}</Title><Button variant="light" onClick={()=>setEditing(true)} disabled={account.archived}>Редактировать цель</Button></div>
 <ErrorNotice error={error}/>{error&&<Button onClick={()=>setRetry(v=>v+1)}>Повторить загрузку</Button>}
 {data&&<><Title order={2}>{money(data.balanceMinor)} / {money(data.config.targetMinor)}</Title><Progress value={Math.max(0,Math.min(100,data.balanceMinor/data.config.targetMinor*100))} aria-label="Прогресс накопления" mt="sm"/>
 <div className="goal-summary"><p>Желаемая дата: <strong>{dateLabel(data.config.deadline)}</strong></p><p>{data.achieved?'Цель достигнута':data.forecastDate?`Прогноз достижения: ${dateLabel(data.forecastDate)}`:'Цель не достигается за 100 лет'}</p>{data.forecastDate>data.config.deadline&&<p>Позже желаемого срока на {Math.round((Date.parse(data.forecastDate)-Date.parse(data.config.deadline))/86400000)} дн.</p>}<p>К желаемому сроку: {money(data.deadlineBalanceMinor)}{data.deadlineBalanceMinor<data.config.targetMinor&&` · не хватает ${money(data.config.targetMinor-data.deadlineBalanceMinor)}`}</p>{data.overdueMinor>0&&<p className="goal-overdue-text">Просрочено: {money(data.overdueMinor)}</p>}</div>
 <div className="goal-actions"><Button onClick={()=>deposit()} disabled={account.archived}>Внести</Button><Button variant="light" onClick={()=>setTransfer({kind:'transfer',sourceAccountId:id})} disabled={account.archived}>Снять</Button><a href={`#/history?accountId=${id}`}>Все операции</a></div>
 <GoalChart data={data}/><Title order={2}>Взносы</Title><p className="field-note">Поступления закрывают взносы по порядку, начиная с самого раннего неоплаченного.</p>
 {rows.length===0&&!busy&&<p>Запланированных взносов нет.</p>}
 <div className="goal-installments">{rows.map((row,i)=><div key={row.date}>
 {(i===0||rows[i-1].date.slice(0,7)!==row.date.slice(0,7))&&<Title order={3} className="goal-month">{new Date(`${row.date}T12:00:00`).toLocaleDateString('ru-RU',{month:'long',year:'numeric'})}</Title>}
 <article className={`goal-installment goal-${row.status}`}><div><strong>{dateLabel(row.date)}</strong><p>{money(row.paidMinor)} / {money(row.amountMinor)}</p><Badge color={row.status==='overdue'?'red':row.status==='paid'?'gray':'blue'}>{({paid:'внесено',overdue:'просрочено',partial:'частично',pending:'запланировано'})[row.status]}</Badge>
 {row.payments.length>0&&<details><summary>Поступления ({row.payments.length})</summary>{row.payments.map(payment=><p key={payment.transactionId}>{dateLabel(payment.date)} · {money(payment.amountMinor)} · <Button variant="subtle" size="compact-sm" onClick={()=>{api<Operation>(`/transactions/${payment.transactionId}`).then(setOperation).catch(e=>setError(message(e)));}}>Операция №{payment.transactionId}</Button></p>)}</details>}</div>
 <div className="goal-actions">{row.paidMinor<row.amountMinor&&<Button variant="light" disabled={account.archived} onClick={()=>deposit(row.amountMinor-row.paidMinor)}>Внести</Button>}{row.date>data.today&&row.paidMinor===0&&<Button variant="subtle" disabled={account.archived} onClick={()=>setInstallment(row)}>Изменить сумму</Button>}</div></article></div>)}</div>
 {rows.length<total&&<Button disabled={busy} variant="light" onClick={()=>setPage(p=>p+1)}>Показать ещё</Button>}</>}
 {busy&&<p role="status">Загружаем цель…</p>}
 {editing&&<AccountForm account={account} onClose={()=>setEditing(false)} onSaved={onChanged}/>}
 {operation&&<OperationForm operation={operation} screen={screen} onClose={()=>setOperation(null)} onSaved={onChanged}/>}
 {transfer&&<OperationForm screen={screen} initial={transfer} onClose={()=>setTransfer(null)} onSaved={onChanged}/>}
 {installment&&<InstallmentForm account={account} row={installment} onClose={()=>setInstallment(null)} onSaved={onChanged}/>}
 </section>;
}
function InstallmentForm({account,row,onClose,onSaved}:{account:Account;row:GoalInstallment;onClose:()=>void;onSaved:(notice:string)=>void}) {
 const [amount,setAmount]=useState(moneyInput(row.amountMinor));const [busy,setBusy]=useState(false);const [error,setError]=useState('');
 return <Modal title={`Взнос ${dateLabel(row.date)}`} busy={busy} onClose={onClose}><form onSubmit={async e=>{e.preventDefault();if(busy)return;setBusy(true);setError('');try{await api(`/goals/${account.id}/installments/${row.date}`,'PUT',{amountMinor:parseMoneyInput(amount)});onSaved('Сумма взноса изменена.');onClose();}catch(e){setError(message(e));}finally{setBusy(false);}}}><TextInput label="Сумма, ₽" required disabled={busy} value={amount} onChange={e=>setAmount(cleanMoneyInput(e.target))}/><ErrorNotice error={error}/><Button type="submit" loading={busy}>Сохранить</Button></form></Modal>;
}

export type Kind = 'expense' | 'income' | 'transfer';
export type Transaction = { sourcePage: number; rowNumber: number; date: string; description: string; amountMinor: number };
export type ParseWarning = { sourcePage: number; message: string };
export type ParseStatementResponse = { transactions: (Transaction & { tags?: string[]; categoryId?: number; otherAccountId?: number; ruleName?: string })[]; warnings: ParseWarning[]; fileHash: string };
export type Account = { type?: "regular" | "goal"; goal?: GoalConfig; monthlyExpenseMinor?: number; monthlyLimitMinor?: number | null; dashboardPosition?: number; id: number; name: string; color: string; icon: string; initialBalanceMinor: number; balanceMinor: number; archived: boolean };
export type Category = { loanPrincipalMinor?: number; monthlyLimitMinor?: number | null; dashboardPosition?: number; id: number; kind: 'expense' | 'income'; name: string; color: string; icon: string; archived: boolean; amountMinor: number };
export type Screen = { monthlyLimitMinor?: number | null; month: string; totalBalanceMinor: number; accounts: Account[]; categories: Category[] };
export type OperationInput = { tags?: string[]; kind: Kind; date: string; amountMinor: number; sourceAccountId?: number; destinationAccountId?: number; categoryId?: number; description: string; comment: string };
export type Operation = OperationInput & { id: number; importId?: number; sourcePage?: number; rowNumber?: number };
export type History = { transactions: Operation[]; total: number; page: number; pageSize: number };
export type ImportRow = Transaction & { parts?: ImportRow[]; localId?: string; amountText?: string; amountError?: string; ruleName?: string; tags?: string[]; categoryId?: number; otherAccountId?: number; comment: string; decision: 'save' | 'skip' | 'keep'; matchToken?: string };
export type Draft = { id: string; fileName: string; fileHash: string; warnings: ParseWarning[]; rows: (ImportRow & { statementNumber: number; amountText?: string; amountError?: string })[] };
export type ImportPayload = { accountId: number; fileHash: string; requestKey?: string; rows: (Omit<ImportRow, "parts"> & { parts?: Pick<ImportRow, "amountMinor" | "categoryId" | "otherAccountId" | "tags" | "comment">[] })[] };
export type ImportCheck = { alreadyImported: boolean; rows: { matches: { transactionId?: number; relatedRows?: { sourcePage: number; rowNumber: number }[]; reason: string }[]; matchToken: string }[] };
export type ImportResult = { id: number; saved: number; skipped: number };

export class ApiError extends Error {
  constructor(message: string, public status = 0) { super(message); }
}
async function request(path: string, method = 'GET', body?: unknown, signal?: AbortSignal) {
  let response: Response;
  try {
    response = await fetch(`/api${path}`, {
      method, cache: 'no-store', signal,
      ...(body instanceof FormData ? { body } : body === undefined ? {} : { headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body) }),
    });
  } catch (error) {
    if (error instanceof DOMException && error.name === 'AbortError') throw error;
    throw new ApiError('Не удалось связаться с локальным сервером. Проверьте, что он запущен.');
  }
  if (!response.ok) {
    const payload = await response.json().catch(() => null) as { error?: string } | null;
    throw new ApiError(payload?.error || 'Не удалось выполнить запрос.', response.status);
  }
  return response;
}
export async function api<T>(path: string, method = 'GET', body?: unknown, signal?: AbortSignal): Promise<T> {
  const response = await request(path, method, body, signal);
  const payload = await response.json().catch(() => null) as T | null;
  if (payload === null) throw new ApiError('Сервер вернул некорректный ответ. Повторите запрос.');
  return payload as T;
}
export async function downloadExcel() {
  const response = await request('/export.xlsx');
  const filename = response.headers.get('Content-Disposition')?.match(/filename="([^"]+)"/)?.[1] ?? 'vypiska.xlsx';
  const url = URL.createObjectURL(await response.blob());
  const anchor = document.createElement('a');
  anchor.href = url;
  anchor.download = filename;
  document.body.append(anchor);
  try {
    anchor.click();
  } finally {
    anchor.remove();
    window.setTimeout(() => URL.revokeObjectURL(url), 30_000);
  }
}
export function parseStatement(file: File, accountId: number) {
  const body = new FormData(); body.append('file', file);
  return api<ParseStatementResponse>(`/parse-statement?accountId=${accountId}`, 'POST', body);
}

export type GoalSchedule = { mode: 'monthly' | 'daily' | 'weekly'; days: Record<string,number>; weekday: number; amountMinor: number };
export type GoalConfig = { targetMinor: number; deadline: string; schedule: GoalSchedule };
export type GoalPoint = { date: string; balanceMinor: number; amountMinor: number; transactionId?: number };
export type GoalInstallment = { date: string; amountMinor: number; paidMinor: number; status: 'paid' | 'overdue' | 'partial' | 'pending'; payments: { transactionId:number;date:string;amountMinor:number }[] };
export type GoalView = { config: GoalConfig; start: string; today: string; balanceMinor:number; overdueMinor:number; deadlineBalanceMinor:number; forecastDate:string; achieved:boolean; horizonExceeded:boolean; actual:GoalPoint[]; forecast:GoalPoint[]; baseline:GoalPoint[]; total:number };
export type GoalInstallments = { installments:GoalInstallment[]; total:number; page:number; pageSize:number };

export type LoanTerms = {
  initialMinor: number;
  startDate: string;
  firstPaymentDate: string;
  monthlyMinor: number;
  annualRateBps: number;
  deadline: string;
};
export type LoanInstallment = {
  date: string;
  amountMinor: number;
  paidMinor: number;
  principalMinor: number;
  interestMinor: number;
  status: 'paid' | 'overdue' | 'partial' | 'pending' | 'settled';
};
export type LoanView = {
  terms: LoanTerms;
  today: string;
  principalMinor: number;
  interestMinor: number;
  payoffMinor: number;
  deadlineDebtMinor: number;
  forecastDate: string;
  paidOff: boolean;
  overpayments: GoalPoint[];
  actual: GoalPoint[];
  baseline: GoalPoint[];
  forecast: GoalPoint[];
  installments: LoanInstallment[];
};

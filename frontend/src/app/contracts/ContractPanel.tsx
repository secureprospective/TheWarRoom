import { useMemo, type ReactNode } from 'react';
import { localDate } from '../clock/labels';
import { useRead } from '../data/useRead';
import type { ContractsProvider, PlayerContract, Reading, Year } from './contract';
import { contractsProvider } from './provider';
import { whatIfProvider, type WhatIf } from './whatif';
import { WhatIfActs } from './WhatIfPanel';

export function ContractReading<T>({
  title,
  endpoint,
  reading,
  error,
  children,
  metadata = true,
  kind,
}: {
  title: string;
  kind?: string;
  endpoint?: string;
  reading?: Reading<T>;
  error?: string;
  children?: ReactNode;
  metadata?: boolean;
}) {
  return (
    <section className="contract-reading" aria-label={title} data-kind={kind} data-endpoint={endpoint}>
      <h4>{title}</h4>
      {error ? (
        <p role="alert">
          Failed · {error}. Retry by reopening this workspace or refreshing from MFL.
        </p>
      ) : !reading ? (
        <p role="status">Reading the MFL mirror… No figures yet.</p>
      ) : reading.status !== 'ok' ? (
        <p role={reading.status === 'failed' ? 'alert' : 'status'}>
          {reading.status === 'not_wired'
            ? 'Not wired'
            : reading.status === 'thin'
              ? 'Too few to judge'
              : 'Failed'}{' '}
          · {reading.absenceReason}
        </p>
      ) : (
        children
      )}
      {reading && metadata && (
        <>
          <p className="contract-source">
            Source: {reading.provenance.source} · As of:{' '}
            {reading.provenance.freshness.fetchedAt
              ? localDate(reading.provenance.freshness.fetchedAt) : 'Not recorded'}
          </p>
          <details>
            <summary>How this is counted</summary>
            <p>{reading.howCounted}</p>
            <p>{reading.provenance.freshness.note}</p>
            <p>
              Method: {reading.method} · Build: {reading.buildStamp}
            </p>
          </details>
        </>
      )}
    </section>
  );
}

function Years({ years }: { years: Year[] }) {
  return (
    <>
      <table className="contract-years" aria-label="Year commitments">
        <thead>
          <tr><th>Year</th><th>Amount</th></tr>
        </thead>
        <tbody>
          {years.map((year) => (
            <tr key={year.season}>
              <th scope="row">{year.season}</th>
              <td className="contract-money">{year.cost.text}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <p className="contract-footnote">
        {[...new Set(years.map((year) => year.reason))].join(' · ')}
      </p>
    </>
  );
}

export function ContractPanel({
  id,
  provider: supplied,
  mine = '',
  whatIf: suppliedWhatIf,
}: {
  id: string;
  mine?: string;
  whatIf?: ReturnType<typeof whatIfProvider>;
  provider?: ContractsProvider;
}) {
  const provider = useMemo(() => supplied ?? contractsProvider(), [supplied]);
  const result = useRead<Reading<PlayerContract>>(id, () => provider.player(id),
    { subscribe: provider.onChange });
  const simulation = useMemo(() => suppliedWhatIf ?? whatIfProvider(), [suppliedWhatIf]);
  const whatif = useRead<Reading<WhatIf>>(mine, () => simulation.query(mine),
    { subscribe: simulation.onChange });
  return (
    <div className="contracts">
      <ContractReading title="Contract years" endpoint="C-06.5" {...result}>
        {result.reading?.value && (
          <>
            <p>
              {result.reading.value.player.name} ·{' '}
              {result.reading.value.player.status || 'Contract status not supplied'}
            </p>
            {result.reading.value.player.info && (
              <p>MFL contract info: {result.reading.value.player.info}</p>
            )}
            <Years years={result.reading.value.years} />
            {mine === result.reading.value.player.franchiseId &&
              <WhatIfActs mine={mine} player={id} value={whatif.reading?.value} />}
          </>
        )}
      </ContractReading>
    </div>
  );
}

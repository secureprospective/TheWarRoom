import type { LineupCheck, LineupReading, Receipt } from './contract';
import { parseLineup, parseLineupCheck } from './parseLineup';
import { parseReceipt } from './parseEnvelope';
import { targetHandOff, targetWithdrawRoster } from './api';

const contractsUnavailable = async (): Promise<never> => {
  throw new Error('Contracts and cap are unavailable in this view; no sample data is substituted.');
};

export async function checkLineup(_franchiseId: string, _starters: string[]): Promise<LineupCheck> {
  return parseLineupCheck(await contractsUnavailable(), 'lineup.check');
}
export async function draftLineup(_franchiseId: string, _starters: string[]): Promise<Receipt> {
  return parseReceipt(await contractsUnavailable());
}
export async function handOff(correlationId: string): Promise<Receipt> {
  return parseReceipt(await targetHandOff(correlationId));
}

export async function lineup(_franchiseId: string): Promise<LineupReading> {
  return parseLineup(await contractsUnavailable());
}

export async function withdrawRoster(correlationId: string): Promise<Receipt> {
  return parseReceipt(await targetWithdrawRoster(correlationId));
}

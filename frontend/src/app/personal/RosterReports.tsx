import { type Report } from '../reports/contract';

export async function readRosterReports(_mine: string): Promise<Report[]> {
  throw new Error('Roster reports are unavailable in this view; no sample data is substituted.');
}

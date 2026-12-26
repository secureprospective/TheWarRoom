import type { Board } from '../reports/contract';
export { parseBoard } from '../reports/contract';
export type { Board } from '../reports/contract';
export type ReportProvider = {
  read(): Promise<Board>; refresh(force: boolean): Promise<void>; openMFL(): Promise<void>;
};
const unavailable = async (): Promise<never> => {
  throw new Error('Draft reports require a hosted league.');
};
export const provider: ReportProvider = {
  read: unavailable,
  refresh: unavailable,
  openMFL: unavailable,
};

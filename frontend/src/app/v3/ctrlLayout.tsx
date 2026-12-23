// Shared layout primitives for Desktop v3 Control Room tab bodies.
import type { CSSProperties, ReactNode } from 'react';

export const St = ({ children }: { children: ReactNode }) =>
  <div className="st"><div className="eng">{children}</div></div>;

export function Panel({ title, badge, children, foot, style, tag }: {
  title: string;
  badge: ReactNode;
  children: ReactNode;
  foot?: ReactNode;
  style?: CSSProperties;
  tag?: ReactNode;
}) {
  return <section className="pc panel sz-L" style={style}>
    <div className="ph">{badge}<b className="pt">{title}</b><span className="sp" />{tag}</div>
    <div className="pb">{children}</div>
    {foot && <div className="pf"><span className="ell">{foot}</span></div>}</section>;
}

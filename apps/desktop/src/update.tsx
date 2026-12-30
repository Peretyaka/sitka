import { useEffect, useState } from 'react';
import { Alert, useAction } from '@sitka/ui';
import { findUpdate, installUpdate } from './daemon';

const OFTEN = 6 * 3600_000;

/** Offers a newer version. Being offline is not an error worth showing. */
export function Update() {
  const [version, setVersion] = useState<string | null>(null);
  const { busy, error, run } = useAction();
  useEffect(() => {
    const check = () => { findUpdate().then(setVersion, () => {}); };
    check();
    const timer = setInterval(check, OFTEN);
    return () => clearInterval(timer);
  }, []);
  if (!version) return null;
  return (
    <>
      <div className="update card" role="status">
        <span><b>Sitka {version} is available.</b> Networks disconnect for a few seconds during the update.</span>
        <button className="primary" disabled={busy} onClick={() => run(installUpdate)}>{busy ? 'Updating…' : 'Update'}</button>
      </div>
      <Alert>{error}</Alert>
    </>
  );
}

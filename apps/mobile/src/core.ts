import { NativeModules } from 'react-native';
import { sentence, type Calls, type Request } from '@sitka/ui/local-api';

const native = NativeModules.Tunnel as {
  call(name: string, request: string): Promise<string>;
  allowed(): Promise<boolean>;
  allow(): Promise<boolean>;
};

export const allowed = () => native.allowed();

export async function call<K extends keyof Calls>(name: K, request: Request = {}): Promise<Calls[K]> {
  try {
    return JSON.parse(await native.call(name, JSON.stringify(request)));
  } catch (e) {
    throw new Error(sentence((e as Error).message ?? String(e)));
  }
}

/** Connects a network. Android asks the user before the first VPN. */
export async function connect(network: Request) {
  if (!await native.allow()) throw new Error('Android has not allowed Sitka to connect. Try again and choose OK.');
  await call('up', network);
}

import { serve } from './http.js';
import { publicControllers } from './public.js';

await serve('api-public', publicControllers);

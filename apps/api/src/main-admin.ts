import { adminControllers } from './admin.js';
import { serve } from './http.js';

await serve('api-admin', adminControllers);

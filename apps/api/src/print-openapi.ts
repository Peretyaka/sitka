import 'reflect-metadata';
import { adminControllers } from './admin.js';
import { openApi } from './openapi.js';

console.log(JSON.stringify(openApi(adminControllers), null, 2));

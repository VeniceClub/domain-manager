import {defineConfig} from 'vite'
import vue from '@vitejs/plugin-vue'
export default defineConfig({plugins:[vue()],server:{proxy:{'/api':'http://127.0.0.1:8081','/health':'http://127.0.0.1:8081'}},build:{rollupOptions:{output:{manualChunks(id){if(id.includes('node_modules/element-plus')||id.includes('node_modules/@element-plus'))return 'element';if(id.includes('node_modules'))return 'vendor'}}}}})

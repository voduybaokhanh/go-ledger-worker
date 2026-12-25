import { Routes } from '@angular/router';

export const routes: Routes = [
  { path: '', pathMatch: 'full', redirectTo: 'orders' },
  {
    path: 'orders',
    title: 'Orders',
    loadComponent: () => import('./features/orders-list/orders-list').then((m) => m.OrdersList),
  },
  {
    // Placed before ':id' so 'new' is not interpreted as an id.
    path: 'orders/new',
    title: 'New order',
    loadComponent: () => import('./features/order-create/order-create').then((m) => m.OrderCreate),
  },
  {
    path: 'orders/:id',
    title: 'Order detail',
    loadComponent: () => import('./features/order-detail/order-detail').then((m) => m.OrderDetail),
  },
  {
    path: '**',
    title: 'Not found',
    loadComponent: () => import('./features/not-found/not-found').then((m) => m.NotFound),
  },
];

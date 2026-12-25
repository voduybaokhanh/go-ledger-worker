import { expect, test } from '@playwright/test';

const body = (customerId: string) => ({ customerId, amountCents: 1999, currency: 'USD' });
const uniq = () => `e2e-${Date.now()}-${Math.floor(Math.random() * 1e6)}`;

test('create an order via the form then see it in the list', async ({ page }) => {
  const customer = uniq();
  await page.goto('/orders/new');
  await page.getByLabel('Customer ID').fill(customer);
  await page.getByLabel('Amount (in cents)').fill('1999');
  await page.getByRole('button', { name: 'Create order' }).click();

  await expect(page.getByRole('heading', { name: 'Order created' })).toBeVisible();
  await page.goto('/orders');
  await expect(page.getByRole('row', { name: new RegExp(customer) })).toBeVisible();
});

test('resending the same Idempotency-Key returns the original order without creating another', async ({
  page,
  request,
}) => {
  const customer = uniq();
  let sentKey = '';
  await page.route('**/api/orders', (route) => {
    if (route.request().method() === 'POST')
      sentKey = route.request().headers()['idempotency-key'] ?? '';
    return route.continue();
  });
  await page.goto('/orders/new');
  await page.getByLabel('Customer ID').fill(customer);
  await page.getByLabel('Amount (in cents)').fill('1999');
  await page.getByRole('button', { name: 'Create order' }).click();
  await expect(page.getByRole('heading', { name: 'Order created' })).toBeVisible();
  const orderId = (await page.locator('dd.mono').first().textContent())?.trim();
  expect(sentKey).not.toBe('');

  const replay = await request.post('/api/orders', {
    headers: { 'Idempotency-Key': sentKey },
    data: body(customer),
  });
  expect(replay.status()).toBe(200);
  expect((await replay.json()).id).toBe(orderId);

  // Same key with different content is rejected instead of overwritten.
  const reused = await request.post('/api/orders', {
    headers: { 'Idempotency-Key': sentKey },
    data: { ...body(customer), amountCents: 5 },
  });
  expect(reused.status()).toBe(422);
});

test('view order detail and see the worker move it to PROCESSED', async ({ page, request }) => {
  const created = await request.post('/api/orders', {
    headers: { 'Idempotency-Key': uniq() },
    data: body(uniq()),
  });
  expect(created.status()).toBe(201);
  const { id } = await created.json();

  await page.goto(`/orders/${id}`);
  await expect(page.getByRole('heading', { name: 'Order detail' })).toBeVisible();
  await expect(page.getByText(id)).toBeVisible();
  await expect(page.getByText('PROCESSED')).toBeVisible({ timeout: 10_000 });
});

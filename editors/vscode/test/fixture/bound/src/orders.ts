declare const db: { query(sql: string): unknown };
const label = 'Select an option from the list';
export const orders = (id: number) => db.query(`SELECT o.Id, o.Nope FROM Billing.dbo.Orders o WHERE o.Id = ${id}`);
export { label };

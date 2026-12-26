package httpsrv

func init() {
	registerAdminModule("orders", "订单与商品", map[string]adminRoute{
		"product_stock_bulk": {h: adminProductStockBulkHandler},
		"pay_orders":         {h: adminPayOrdersHandler, ro: true},
		"pay_orders_purge":   {h: adminPayOrdersPurgeHandler},
		"refund_list":        {h: adminRefundHandler, ro: true},
		"refund_review":      {h: adminRefundHandler},
		"redeem_create":      {h: (*Server).adminRedeem},
		"redeem_list":        {h: (*Server).adminRedeem, ro: true},
		"redeem_void":        {h: (*Server).adminRedeem},
		"redeem_delete":      {h: (*Server).adminRedeem},
		"products_list":      {h: (*Server).adminProducts, ro: true},
		"product_save":       {h: (*Server).adminProducts},
		"product_delete":     {h: (*Server).adminProducts},
		"product_restock":    {h: (*Server).adminProducts},
	})
}

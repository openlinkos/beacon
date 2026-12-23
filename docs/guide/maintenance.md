# Maintenance

## Plan maintenance {#plan}

1. Open **Monitoring › Maintenance** and press **Add maintenance**.

2. Give it a title and choose the monitors it affects. The title and the description appear on your status pages.

3. Choose when it starts and ends, at most 7 days apart.

   ![The Add maintenance dialog with monitors and times chosen](/media/guide/maintenance-add-en.webp)

4. Press **Add maintenance**.

Until it ends, these monitors raise no alerts, and the time does not count against their uptime. [Status pages](status-pages.md) that show them announce it beforehand, and say **Under maintenance** while it lasts.

## Maintenance that repeats {#repeat}

For a restart every Sunday night, choose **Weekly** under **Repeats**, then the day, the start and the length. It can also repeat every few days, every month or by a cron expression.

If you do not know when it will end, choose **Until ended**.

## End it early {#end}

Click the maintenance in the list to unfold it, and press **End maintenance**. If it has not begun, press **Call off maintenance**.

## Next {#next}

- [Notifications](notifications.md)
- [Status pages](status-pages.md)

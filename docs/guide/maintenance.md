# Maintenance

## Plan maintenance {#plan}

Downtime you know about in advance, such as an upgrade or a migration, can be planned as maintenance, so that you receive no needless alerts while it lasts.

1. Open **Monitoring › Maintenance** and click **Add maintenance**.

2. Enter a **Title** and tick the monitors that will be affected. The title and the **Description** are shown on your status pages.

3. Set **Starts** and **Ends**, at most 7 days apart.

   ![The Add maintenance dialog with monitors and times chosen](/media/guide/maintenance-add-en.webp)

4. Click **Add maintenance**.

During maintenance these monitors raise no alerts, and the downtime does not count against their uptime. [Status pages](status-pages.md) that show them announce it beforehand and show **Under maintenance** once it starts.

## Repeat maintenance on a schedule {#repeat}

Regular work, such as a restart early every Sunday, need not be added each time. Select **Weekly** under **Repeats**, tick the days, and fill in **At** and **For (minutes)**. You can also choose **Every few days** or **Monthly**, or write a **Cron** expression.

If you cannot say when the work will finish, select **Until ended**, and click **End maintenance** when it is done.

## End maintenance early {#end}

When the work finishes early, click the maintenance in the list to expand it, then click **End maintenance**. The monitors alert again immediately. To cancel maintenance that has not started and is no longer needed, expand it and click **Call off maintenance**.

## Next {#next}

- [Set up notifications](notifications.md)
- [Publish a status page](status-pages.md)
